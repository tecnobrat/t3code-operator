package webadmin

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	t3codev1alpha1 "github.com/tecnobrat/t3code-operator/api/v1alpha1"
	"github.com/tecnobrat/t3code-operator/internal/environment"
)

const (
	adminGroup   = "t3code-admins"
	userHeader   = "X-Auth-User"
	groupsHeader = "X-Auth-Groups"
)

func uiManaged(env *t3codev1alpha1.T3Environment) {
	env.Labels = map[string]string{environment.ManagedByLabel: ManagedByValue}
}

func newEnv(name string, mutate ...func(*t3codev1alpha1.T3Environment)) *t3codev1alpha1.T3Environment {
	env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: name}}
	for _, m := range mutate {
		m(env)
	}
	return env
}

func newClient(t *testing.T, funcs *interceptor.Funcs, objs ...client.Object) client.WithWatch {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := t3codev1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	b := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...)
	if funcs != nil {
		b = b.WithInterceptorFuncs(*funcs)
	}
	return b.Build()
}

func handler(c client.Client) http.Handler {
	s := &Server{Client: c, AdminGroup: adminGroup, UserHeader: userHeader, GroupsHeader: groupsHeader, GroupsSeparator: "|", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	return s.Handler()
}

func request(h http.Handler, method, path, groups string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set(userHeader, "alice")
	if groups != "" {
		req.Header.Set(groupsHeader, groups)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func asAdmin(h http.Handler, method, path string, form url.Values) *httptest.ResponseRecorder {
	return request(h, method, path, "users|"+adminGroup, form)
}

func get(t *testing.T, c client.Client, name string) *t3codev1alpha1.T3Environment {
	t.Helper()
	env := &t3codev1alpha1.T3Environment{}
	if err := c.Get(context.Background(), client.ObjectKey{Name: name}, env); err != nil {
		t.Fatalf("get %s: %v", name, err)
	}
	return env
}

func TestRejectsNonAdmins(t *testing.T) {
	h := handler(newClient(t, nil, newEnv("alice", uiManaged)))
	for _, tc := range []struct{ method, path, groups string }{
		{http.MethodGet, "/", ""},
		{http.MethodGet, "/", "users"},
		{http.MethodGet, "/", "t3code-admins-extra"},
		{http.MethodGet, "/envs/alice", "users"},
		{http.MethodPost, "/new", "users"},
		{http.MethodPost, "/envs/alice", ""},
	} {
		if rec := request(h, tc.method, tc.path, tc.groups, nil); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s with groups %q: status = %d, want 403", tc.method, tc.path, tc.groups, rec.Code)
		}
	}
}

func TestHealthzSkipsAdminCheck(t *testing.T) {
	h := handler(newClient(t, nil))
	if rec := request(h, http.MethodGet, "/healthz", "", nil); rec.Code != http.StatusOK {
		t.Errorf("GET /healthz without groups: status = %d, want 200", rec.Code)
	}
	if rec := request(h, http.MethodPost, "/healthz", "", nil); rec.Code != http.StatusForbidden {
		t.Errorf("POST /healthz without groups: status = %d, want 403", rec.Code)
	}
}

func TestAdminGroupMatchesAnySeparatedGroup(t *testing.T) {
	s := &Server{Client: newClient(t, nil), AdminGroup: adminGroup, UserHeader: userHeader, GroupsHeader: groupsHeader, GroupsSeparator: ",", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for groups, want := range map[string]int{
		"users, " + adminGroup:  http.StatusOK,
		"users|" + adminGroup:   http.StatusForbidden,
		adminGroup + "-viewers": http.StatusForbidden,
	} {
		if rec := request(s.Handler(), http.MethodGet, "/", groups, nil); rec.Code != want {
			t.Errorf("groups %q: status = %d, want %d", groups, rec.Code, want)
		}
	}
}

func TestRejectsCrossOriginPosts(t *testing.T) {
	c := newClient(t, nil)
	req := httptest.NewRequest(http.MethodPost, "/new", strings.NewReader(url.Values{"name": {"bob"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set(groupsHeader, adminGroup)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	handler(c).ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	err := c.Get(context.Background(), client.ObjectKey{Name: "bob"}, &t3codev1alpha1.T3Environment{})
	if !apierrors.IsNotFound(err) {
		t.Errorf("environment was created by a cross-site request: %v", err)
	}
}

func TestListShowsEnvironmentsSortedWithManager(t *testing.T) {
	c := newClient(t, nil,
		newEnv("zed", func(e *t3codev1alpha1.T3Environment) {
			e.Labels = map[string]string{environment.ManagedByLabel: "argocd"}
		}),
		newEnv("alice", uiManaged, func(e *t3codev1alpha1.T3Environment) {
			e.Status.URL = "https://alice.t3.test"
			e.Status.Conditions = []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, Reason: "Available"}}
		}),
		newEnv("bob"),
	)
	rec := asAdmin(handler(c), http.MethodGet, "/", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{`href="https://alice.t3.test"`, "Managed here", "Managed by argocd", "Managed by external", `<span class="pill ok">Ready</span>`} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
	if a, b, z := strings.Index(body, "/envs/alice"), strings.Index(body, "/envs/bob"), strings.Index(body, "/envs/zed"); a >= b || b >= z {
		t.Errorf("environments not sorted by name: alice=%d bob=%d zed=%d", a, b, z)
	}
}

func TestShowDisablesFormForExternallyManaged(t *testing.T) {
	h := handler(newClient(t, nil, newEnv("alice", uiManaged), newEnv("bob")))
	if body := asAdmin(h, http.MethodGet, "/envs/alice", nil).Body.String(); !strings.Contains(body, `<fieldset class="form">`) {
		t.Error("UI-managed environment rendered a disabled form")
	}
	if body := asAdmin(h, http.MethodGet, "/envs/bob", nil).Body.String(); !strings.Contains(body, `<fieldset class="form" disabled>`) {
		t.Error("externally managed environment rendered an editable form")
	}
	if rec := asAdmin(h, http.MethodGet, "/envs/nobody", nil); rec.Code != http.StatusNotFound {
		t.Errorf("missing environment: status = %d, want 404", rec.Code)
	}
}

func TestCreateLabelsEnvironmentAsUIManaged(t *testing.T) {
	c := newClient(t, nil)
	rec := asAdmin(handler(c), http.MethodPost, "/new", url.Values{
		"name":          {"carol"},
		"owner":         {"carol-sso"},
		"displayName":   {"Carol's box"},
		"storageSize":   {"20Gi"},
		"storageClass":  {"fast"},
		"cpuRequest":    {"500m"},
		"memoryLimit":   {"4Gi"},
		"suspend":       {"on"},
		"tailscale":     {"on"},
		"image":         {""},
		"channel":       {"nightly"},
		"version":       {"0.1.14-nightly.20261201.5564"},
		"memoryRequest": {""},
	})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/envs/carol" {
		t.Fatalf("status = %d location = %q", rec.Code, rec.Header().Get("Location"))
	}
	env := get(t, c, "carol")
	if !Managed(env) {
		t.Errorf("labels = %v, want managed-by %s", env.Labels, ManagedByValue)
	}
	spec := env.Spec
	if spec.Owner != "carol-sso" || spec.DisplayName != "Carol's box" || !spec.Suspend || spec.Image != "" || spec.Channel != t3codev1alpha1.ChannelNightly ||
		spec.Version != "0.1.14-nightly.20261201.5564" || !spec.Tailscale.Enabled {
		t.Errorf("spec = %+v", spec)
	}
	if spec.Storage.Size.String() != "20Gi" || spec.Storage.StorageClassName == nil || *spec.Storage.StorageClassName != "fast" {
		t.Errorf("storage = %+v", spec.Storage)
	}
	if spec.Resources.Requests.Cpu().String() != "500m" || spec.Resources.Limits.Memory().String() != "4Gi" {
		t.Errorf("resources = %+v", spec.Resources)
	}
	if _, ok := spec.Resources.Requests["memory"]; ok {
		t.Error("blank memory request was set")
	}
}

func TestCreateRejectsBadQuantityInline(t *testing.T) {
	c := newClient(t, nil)
	rec := asAdmin(handler(c), http.MethodPost, "/new", url.Values{"name": {"dave"}, "cpuLimit": {"lots"}})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "CPU limit") {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `value="dave"`) {
		t.Error("form values were not kept")
	}
}

func TestCreateShowsAPIValidationErrorsInline(t *testing.T) {
	c := newClient(t, &interceptor.Funcs{
		Create: func(context.Context, client.WithWatch, client.Object, ...client.CreateOption) error {
			return apierrors.NewInvalid(schema.GroupKind{Group: "t3code.tecnobrat.com", Kind: "T3Environment"}, "Bad.Name", nil)
		},
	})
	rec := asAdmin(handler(c), http.MethodPost, "/new", url.Values{"name": {"Bad.Name"}})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "is invalid") {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body)
	}
}

func TestCreateExistingNameConflicts(t *testing.T) {
	c := newClient(t, nil, newEnv("erin"))
	rec := asAdmin(handler(c), http.MethodPost, "/new", url.Values{"name": {"erin"}})
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", rec.Code)
	}
	if Managed(get(t, c, "erin")) {
		t.Error("existing environment was relabelled")
	}
}

func editForm(env *t3codev1alpha1.T3Environment) url.Values {
	return url.Values{
		"resourceVersion": {env.ResourceVersion},
		"owner":           {"alice"},
		"image":           {"registry.test/custom:1"},
		"cpuRequest":      {"1"},
		"memoryLimit":     {"8Gi"},
	}
}

func TestUpdatePatchesEditableFieldsAndKeepsOthers(t *testing.T) {
	c := newClient(t, nil, newEnv("alice", uiManaged, func(e *t3codev1alpha1.T3Environment) {
		e.Spec.Suspend = true
		e.Spec.Tailscale.Enabled = true
		e.Spec.Storage.Size = resource.MustParse("50Gi")
		e.Spec.Resources.Limits = corev1.ResourceList{"cpu": resource.MustParse("2"), "nvidia.com/gpu": resource.MustParse("1")}
	}))
	env := get(t, c, "alice")
	page := asAdmin(handler(c), http.MethodGet, "/envs/alice", nil)
	if !strings.Contains(page.Body.String(), `name="tailscale" checked`) {
		t.Error("edit form did not show Tailscale enabled")
	}
	rec := asAdmin(handler(c), http.MethodPost, "/envs/alice", editForm(env))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body)
	}
	spec := get(t, c, "alice").Spec
	if spec.Image != "registry.test/custom:1" || spec.Owner != "alice" || spec.Suspend || spec.Tailscale.Enabled {
		t.Errorf("spec = %+v", spec)
	}
	if spec.Resources.Requests.Cpu().String() != "1" || spec.Resources.Limits.Memory().String() != "8Gi" {
		t.Errorf("resources = %+v", spec.Resources)
	}
	if _, ok := spec.Resources.Limits["cpu"]; ok {
		t.Error("cleared CPU limit is still set")
	}
	if gpu := spec.Resources.Limits["nvidia.com/gpu"]; gpu.String() != "1" {
		t.Errorf("non-form resource was dropped: limits = %v", spec.Resources.Limits)
	}
	if spec.Storage.Size.String() != "50Gi" {
		t.Errorf("storage changed: %+v", spec.Storage)
	}
}

func TestUpdateRejectsExternallyManaged(t *testing.T) {
	c := newClient(t, nil, newEnv("bob"))
	env := get(t, c, "bob")
	if rec := asAdmin(handler(c), http.MethodPost, "/envs/bob", editForm(env)); rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if get(t, c, "bob").Spec.Image != "" {
		t.Error("externally managed environment was changed")
	}
}

func TestUpdateWithStaleResourceVersionConflicts(t *testing.T) {
	c := newClient(t, nil, newEnv("alice", uiManaged))
	stale := get(t, c, "alice")
	fresh := stale.DeepCopy()
	fresh.Spec.Owner = "someone-else"
	if err := c.Update(context.Background(), fresh); err != nil {
		t.Fatal(err)
	}
	rec := asAdmin(handler(c), http.MethodPost, "/envs/alice", editForm(stale))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "changed since you loaded it") {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body)
	}
	if got := get(t, c, "alice").Spec; got.Owner != "someone-else" || got.Image != "" {
		t.Errorf("stale edit was applied: %+v", got)
	}
}

func TestUpdateRequiresResourceVersion(t *testing.T) {
	c := newClient(t, nil, newEnv("alice", uiManaged))
	if rec := asAdmin(handler(c), http.MethodPost, "/envs/alice", url.Values{"image": {"x"}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestAPIFailuresRenderErrorPage(t *testing.T) {
	c := newClient(t, &interceptor.Funcs{
		List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
			return errors.New("apiserver down")
		},
	})
	rec := asAdmin(handler(c), http.MethodGet, "/", nil)
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "Could not list environments") {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "apiserver down") {
		t.Error("internal error leaked into the page")
	}
}

func TestNewFormRenders(t *testing.T) {
	rec := asAdmin(handler(newClient(t, nil)), http.MethodGet, "/new", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `action="/new"`) {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body)
	}
}

func TestShowsNotReadyReason(t *testing.T) {
	c := newClient(t, nil, newEnv("alice", func(e *t3codev1alpha1.T3Environment) {
		e.Status.Conditions = []metav1.Condition{{Type: "Ready", Status: metav1.ConditionFalse, Reason: "Progressing", Message: "waiting for the pod"}}
	}))
	body := asAdmin(handler(c), http.MethodGet, "/envs/alice", nil).Body.String()
	for _, want := range []string{`<span class="pill warn">Progressing</span>`, "waiting for the pod"} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
}

func TestShowsRunningImage(t *testing.T) {
	c := newClient(t, nil, newEnv("alice", func(e *t3codev1alpha1.T3Environment) {
		e.Spec.Version = "0.1.13"
		e.Status.Image = "registry.test/environment:0.1.13@sha256:abc"
	}))
	body := asAdmin(handler(c), http.MethodGet, "/envs/alice", nil).Body.String()
	for _, want := range []string{"<code>registry.test/environment:0.1.13@sha256:abc</code>", `name="version" value="0.1.13"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
}

func TestUpdateRejectsBadQuantityInline(t *testing.T) {
	c := newClient(t, nil, newEnv("alice", uiManaged))
	form := editForm(get(t, c, "alice"))
	form.Set("memoryRequest", "plenty")
	rec := asAdmin(handler(c), http.MethodPost, "/envs/alice", form)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "memory request") {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body)
	}
}

func TestCreateRejectsBadStorageSizeInline(t *testing.T) {
	rec := asAdmin(handler(newClient(t, nil)), http.MethodPost, "/new", url.Values{"name": {"dave"}, "storageSize": {"big"}})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "storage size") {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body)
	}
}

func TestWriteFailuresRenderErrorPage(t *testing.T) {
	boom := errors.New("apiserver down")
	c := newClient(t, &interceptor.Funcs{
		Create: func(context.Context, client.WithWatch, client.Object, ...client.CreateOption) error { return boom },
		Patch: func(context.Context, client.WithWatch, client.Object, client.Patch, ...client.PatchOption) error {
			return boom
		},
	}, newEnv("alice", uiManaged))
	h := handler(c)
	for _, tc := range []struct {
		path   string
		form   url.Values
		action string
	}{
		{"/new", url.Values{"name": {"bob"}}, "Could not create environment"},
		{"/envs/alice", editForm(get(t, c, "alice")), "Could not update environment"},
	} {
		rec := asAdmin(h, http.MethodPost, tc.path, tc.form)
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), tc.action) {
			t.Errorf("POST %s: status = %d body = %s", tc.path, rec.Code, rec.Body)
		}
	}
}

func TestReadFailureRendersErrorPage(t *testing.T) {
	c := newClient(t, &interceptor.Funcs{
		Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
			return errors.New("apiserver down")
		},
	})
	rec := asAdmin(handler(c), http.MethodGet, "/envs/alice", nil)
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "Could not read environment") {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body)
	}
}

func TestServeShutsDownWithContext(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Client: newClient(t, nil), AdminGroup: adminGroup, UserHeader: userHeader, GroupsHeader: groupsHeader, GroupsSeparator: "|", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.serve(ctx, ln) }()

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+ln.Addr().String()+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(groupsHeader, adminGroup)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.StatusCode)
	}

	cancel()
	if err := <-done; err != nil {
		t.Errorf("serve returned %v after shutdown", err)
	}
}

func TestStartFailsOnBadAddress(t *testing.T) {
	s := &Server{Addr: "not-an-address", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := s.Start(context.Background()); err == nil {
		t.Fatal("Start succeeded on an invalid address")
	}
}

func TestShowFillsFormFromSpec(t *testing.T) {
	class := "fast"
	c := newClient(t, nil, newEnv("alice", uiManaged, func(e *t3codev1alpha1.T3Environment) {
		e.Spec.Storage = t3codev1alpha1.StorageSpec{Size: resource.MustParse("20Gi"), StorageClassName: &class}
		e.Spec.Resources.Requests = corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("250m")}
	}))
	body := asAdmin(handler(c), http.MethodGet, "/envs/alice", nil).Body.String()
	for _, want := range []string{`name="cpuRequest" value="250m"`, "20Gi, class fast"} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
}
