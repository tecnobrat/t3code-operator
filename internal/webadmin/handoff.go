package webadmin

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	t3codev1alpha1 "github.com/tecnobrat/t3code-operator/api/v1alpha1"
	"github.com/tecnobrat/t3code-operator/internal/admin/session"
	"github.com/tecnobrat/t3code-operator/internal/environment"
)

type handoff struct {
	grant     session.Grant
	challenge string
	deadline  time.Time
}

type handoffs struct {
	mu      sync.Mutex
	pending map[string]handoff
}

func (o *OIDC) authorizeOwner(w http.ResponseWriter, r *http.Request, c client.Client, id identity) {
	host, challenge := r.URL.Query().Get("host"), r.URL.Query().Get("challenge")
	name, ok := strings.CutSuffix(host, o.suffix)
	digest, err := base64.RawURLEncoding.DecodeString(challenge)
	if !ok || len(validation.IsDNS1123Label(name)) != 0 || len(validation.IsDNS1123Subdomain(host)) != 0 || err != nil || len(digest) != 32 {
		http.Error(w, "invalid environment login", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), apiTimeout)
	defer cancel()
	var env t3codev1alpha1.T3Environment
	if c.Get(ctx, client.ObjectKey{Name: name}, &env) != nil || env.Spec.Suspend || env.DeletionTimestamp != nil || environment.Owner(&env) != id.User {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	host = env.Name + o.suffix
	code := o.handoffs.issue(session.Grant{Host: host, User: id.User, Expires: id.Expires}, challenge)
	if code == "" {
		http.Error(w, "too many pending logins", http.StatusServiceUnavailable)
		return
	}
	http.Redirect(w, r, "https://"+host+environment.AdminPathPrefix+"/oauth/callback?code="+code, http.StatusSeeOther)
}

func (h *handoffs) issue(g session.Grant, challenge string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pending == nil {
		h.pending = make(map[string]handoff)
	}
	now := time.Now()
	maps.DeleteFunc(h.pending, func(_ string, v handoff) bool { return !now.Before(v.deadline) })
	if len(h.pending) >= 4096 {
		return ""
	}
	code := rand.Text()
	h.pending[code] = handoff{grant: g, challenge: challenge, deadline: now.Add(time.Minute)}
	return code
}

func (h *handoffs) redeem(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if r.ParseForm() != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	code := r.PostForm.Get("code")
	h.mu.Lock()
	ticket, ok := h.pending[code]
	delete(h.pending, code)
	h.mu.Unlock()
	now := time.Now()
	verifier := r.PostForm.Get("verifier")
	if !ok || !now.Before(ticket.deadline) || !now.Before(ticket.grant.Expires) || ticket.grant.Host != r.PostForm.Get("host") ||
		len(verifier) != 43 || oauth2.S256ChallengeFromVerifier(verifier) != ticket.challenge {
		http.Error(w, "invalid login", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(ticket.grant)
}
