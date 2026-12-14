package webadmin

import (
	"context"
	"embed"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	t3codev1alpha1 "github.com/tecnobrat/t3code-operator/api/v1alpha1"
	"github.com/tecnobrat/t3code-operator/internal/environment"
	"github.com/tecnobrat/t3code-operator/internal/ui"
)

const (
	// ManagedByValue on a T3Environment's managed-by label opts it into editing here; anything else is read-only
	// so the UI never fights GitOps or kubectl over the same object.
	ManagedByValue = "t3code-admin"
	apiTimeout     = 30 * time.Second
)

//go:embed templates/*.html
var templateFS embed.FS

var templates = template.Must(template.New("").Funcs(ui.Funcs()).ParseFS(templateFS, "templates/*.html"))

// +kubebuilder:rbac:groups=t3code.tecnobrat.com,resources=t3environments,verbs=create;patch

type Server struct {
	OIDC            *OIDC
	Addr            string
	Client          client.Client
	AdminGroup      string
	UserHeader      string
	GroupsHeader    string
	GroupsSeparator string
	Log             *slog.Logger
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.list)
	mux.HandleFunc("GET /new", s.newForm)
	mux.HandleFunc("POST /new", s.create)
	mux.HandleFunc("GET /envs/{name}", s.show)
	mux.HandleFunc("POST /envs/{name}", s.update)

	root := http.NewServeMux()
	root.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	protected := http.NewCrossOriginProtection().Handler(mux)
	if s.OIDC != nil {
		root.Handle("/", s.OIDC.handler(s, protected))
	} else {
		root.Handle("/", s.requireAdmin(protected))
	}
	return root
}

func (s *Server) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		groups := strings.Split(r.Header.Get(s.GroupsHeader), s.GroupsSeparator)
		if !slices.ContainsFunc(groups, func(g string) bool { return strings.TrimSpace(g) == s.AdminGroup }) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func Managed(env *t3codev1alpha1.T3Environment) bool {
	return env.Labels[environment.ManagedByLabel] == ManagedByValue
}

func managedBy(env *t3codev1alpha1.T3Environment) string {
	switch v := env.Labels[environment.ManagedByLabel]; v {
	case ManagedByValue:
		return "UI"
	case "":
		return "external"
	default:
		return v
	}
}

type page struct {
	User string
}

func (s *Server) pageFor(r *http.Request) page { return page{User: r.Header.Get(s.UserHeader)} }

type listData struct {
	page
	Envs []listRow
}

type listRow struct {
	Name, Owner, URL, Ready, ManagedBy string
	Suspended                          bool
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), apiTimeout)
	defer cancel()
	var envs t3codev1alpha1.T3EnvironmentList
	if err := s.Client.List(ctx, &envs); err != nil {
		s.fail(w, r, "list environments", err)
		return
	}
	rows := make([]listRow, 0, len(envs.Items))
	for i := range envs.Items {
		rows = append(rows, rowFor(&envs.Items[i]))
	}
	slices.SortFunc(rows, func(a, b listRow) int { return strings.Compare(a.Name, b.Name) })
	s.render(w, http.StatusOK, "list.html", listData{page: s.pageFor(r), Envs: rows})
}

func rowFor(env *t3codev1alpha1.T3Environment) listRow {
	return listRow{
		Name:      env.Name,
		Owner:     environment.Owner(env),
		URL:       env.Status.URL,
		Ready:     readyText(readyCondition(env)),
		ManagedBy: managedBy(env),
		Suspended: env.Spec.Suspend,
	}
}

type envPage struct {
	page
	Env      *t3codev1alpha1.T3Environment
	Row      listRow
	Ready    *metav1.Condition
	Editable bool
	Form     envForm
	Error    string
}

func (s *Server) newEnvPage(r *http.Request, env *t3codev1alpha1.T3Environment, form envForm, errMsg string) envPage {
	return envPage{
		page:     s.pageFor(r),
		Env:      env,
		Row:      rowFor(env),
		Ready:    readyCondition(env),
		Editable: Managed(env),
		Form:     form,
		Error:    errMsg,
	}
}

func (s *Server) newForm(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusOK, "new.html", envPage{page: s.pageFor(r)})
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	form := formFromRequest(r)
	env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{
		Name:   form.Name,
		Labels: map[string]string{environment.ManagedByLabel: ManagedByValue},
	}}
	if err := form.applyCreate(env); err != nil {
		s.render(w, http.StatusUnprocessableEntity, "new.html", envPage{page: s.pageFor(r), Form: form, Error: err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), apiTimeout)
	defer cancel()
	if err := s.Client.Create(ctx, env); err != nil {
		if status, msg, ok := userError(err); ok {
			s.render(w, status, "new.html", envPage{page: s.pageFor(r), Form: form, Error: msg})
			return
		}
		s.fail(w, r, "create environment", err)
		return
	}
	http.Redirect(w, r, "/envs/"+env.Name, http.StatusSeeOther)
}

func (s *Server) show(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), apiTimeout)
	defer cancel()
	env, ok := s.get(ctx, w, r)
	if !ok {
		return
	}
	s.render(w, http.StatusOK, "env.html", s.newEnvPage(r, env, formFromEnv(env), ""))
}

func (s *Server) update(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), apiTimeout)
	defer cancel()
	env, ok := s.get(ctx, w, r)
	if !ok {
		return
	}
	if !Managed(env) {
		http.Error(w, "environment is managed outside this admin", http.StatusForbidden)
		return
	}
	form := formFromRequest(r)
	if form.ResourceVersion == "" {
		http.Error(w, "missing resource version", http.StatusBadRequest)
		return
	}
	current := env.DeepCopy()
	base := env.DeepCopy()
	base.ResourceVersion = form.ResourceVersion
	if err := form.applyUpdate(env); err != nil {
		s.render(w, http.StatusUnprocessableEntity, "env.html", s.newEnvPage(r, current, form, err.Error()))
		return
	}
	if err := s.Client.Patch(ctx, env, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})); err != nil {
		if status, msg, ok := userError(err); ok {
			s.render(w, status, "env.html", s.newEnvPage(r, current, form, msg))
			return
		}
		s.fail(w, r, "update environment", err)
		return
	}
	http.Redirect(w, r, "/envs/"+env.Name, http.StatusSeeOther)
}

func (s *Server) get(ctx context.Context, w http.ResponseWriter, r *http.Request) (*t3codev1alpha1.T3Environment, bool) {
	env := &t3codev1alpha1.T3Environment{}
	if err := s.Client.Get(ctx, client.ObjectKey{Name: r.PathValue("name")}, env); err != nil {
		if apierrors.IsNotFound(err) {
			http.NotFound(w, r)
			return nil, false
		}
		s.fail(w, r, "read environment", err)
		return nil, false
	}
	return env, true
}

// userError maps API rejections the user can fix from the form to a status and message; anything else is a
// server-side failure.
func userError(err error) (int, string, bool) {
	switch {
	case apierrors.IsConflict(err):
		return http.StatusConflict, "This environment changed since you loaded it. Reload the page and try again.", true
	case apierrors.IsAlreadyExists(err):
		return http.StatusConflict, err.Error(), true
	case apierrors.IsInvalid(err), apierrors.IsBadRequest(err):
		return http.StatusUnprocessableEntity, err.Error(), true
	default:
		return 0, "", false
	}
}

func readyCondition(env *t3codev1alpha1.T3Environment) *metav1.Condition {
	return meta.FindStatusCondition(env.Status.Conditions, "Ready")
}

func readyText(c *metav1.Condition) string {
	if c == nil {
		return "Unknown"
	}
	if c.Status == metav1.ConditionTrue {
		return "Ready"
	}
	return c.Reason
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, action string, err error) {
	s.Log.Error("web admin action failed", "action", action, "error", err)
	s.render(w, http.StatusInternalServerError, "error.html", struct {
		page
		Action string
	}{s.pageFor(r), action})
}

func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := templates.ExecuteTemplate(w, name, data); err != nil {
		s.Log.Error("render template", "template", name, "error", err)
	}
}

func (s *Server) Start(ctx context.Context) error {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", s.Addr)
	if err != nil {
		return err
	}
	return s.serve(ctx, ln)
}

func (s *Server) serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	s.Log.Info("web admin listening", "addr", ln.Addr().String())

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}
