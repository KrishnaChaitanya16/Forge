// Package apiserver implements the Forge REST API used by the gateway and CLI.
package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
)

// Server handles Forge API requests.
type Server struct {
	client client.Client
}

// New returns a Server backed by the given controller-runtime client.
func New(c client.Client) *Server {
	return &Server{client: c}
}

// Handler returns an http.Handler with all routes registered.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/api/v1/environments", s.handleEnvironments)
	mux.HandleFunc("/api/v1/environments/", s.handleEnvironment)
	// Liveness/readiness endpoint probed by the Helm chart.
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	return mux
}

// ── routing ────────────────────────────────────────────────────────────────────

// handleEnvironments: GET /api/v1/environments
func (s *Server) handleEnvironments(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.listEnvironments(w, r)
}

// handleEnvironment dispatches sub-paths:
//
//	GET    /api/v1/environments/{name}
//	DELETE /api/v1/environments/{name}
//	POST   /api/v1/environments/{name}/restore
//	POST   /api/v1/environments/{name}/pin
//	DELETE /api/v1/environments/{name}/pin
func (s *Server) handleEnvironment(w http.ResponseWriter, r *http.Request) {
	// Strip prefix and split path segments.
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/environments/")
	parts := strings.SplitN(path, "/", 2)
	name := parts[0]
	if name == "" {
		http.Error(w, "missing environment name", http.StatusBadRequest)
		return
	}

	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			s.getEnvironment(w, r, name)
		case http.MethodDelete:
			s.deleteEnvironment(w, r, name)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
		return
	}

	sub := parts[1]
	switch {
	case sub == "restore" && r.Method == http.MethodPost:
		s.restoreEnvironment(w, r, name)
	case sub == "pin" && r.Method == http.MethodPost:
		s.setPinned(w, r, name, true)
	case sub == "pin" && r.Method == http.MethodDelete:
		s.setPinned(w, r, name, false)
	default:
		http.Error(w, "not found", http.StatusNotFound)
	}
}

// ── handlers ───────────────────────────────────────────────────────────────────

func (s *Server) listEnvironments(w http.ResponseWriter, r *http.Request) {
	var list v1alpha1.EnvironmentList
	if err := s.client.List(r.Context(), &list); err != nil {
		jsonError(w, "list failed: "+err.Error(), http.StatusInternalServerError)
		return
	}
	jsonOK(w, envListResponse(list.Items))
}

func (s *Server) getEnvironment(w http.ResponseWriter, r *http.Request, name string) {
	env, err := s.fetch(r.Context(), name)
	if err != nil {
		writeClientError(w, err)
		return
	}
	jsonOK(w, envResponse(env))
}

func (s *Server) deleteEnvironment(w http.ResponseWriter, r *http.Request, name string) {
	env, err := s.fetch(r.Context(), name)
	if err != nil {
		writeClientError(w, err)
		return
	}
	if err := s.client.Delete(r.Context(), env); err != nil {
		jsonError(w, "delete failed: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type restoreRequest struct {
	Trigger string `json:"trigger"` // reactive | predictive | manual
}

func (s *Server) restoreEnvironment(w http.ResponseWriter, r *http.Request, name string) {
	var req restoreRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid body: "+err.Error(), http.StatusBadRequest)
		return
	}
	if req.Trigger == "" {
		req.Trigger = "manual"
	}

	env, err := s.fetch(r.Context(), name)
	if err != nil {
		writeClientError(w, err)
		return
	}

	switch env.Status.LifecycleState {
	case v1alpha1.StateActive, v1alpha1.StateProvisioning, v1alpha1.StateRestoring:
		// Already on its way — return 202 immediately.
		w.WriteHeader(http.StatusAccepted)
		return
	case v1alpha1.StateTerminating, v1alpha1.StateTerminated:
		jsonError(w, "environment is terminating", http.StatusGone)
		return
	}

	log.FromContext(r.Context()).Info("restore requested", "env", name, "trigger", req.Trigger)

	patch := client.MergeFrom(env.DeepCopy())
	env.Status.LifecycleState = v1alpha1.StateRestoring
	env.Status.RestorationTrigger = req.Trigger
	if err := s.client.Status().Patch(r.Context(), env, patch); err != nil {
		jsonError(w, "patch failed: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) setPinned(w http.ResponseWriter, r *http.Request, name string, pin bool) {
	env, err := s.fetch(r.Context(), name)
	if err != nil {
		writeClientError(w, err)
		return
	}

	desired := "normal"
	if pin {
		desired = "pinned"
	}
	if env.Spec.Lifecycle.Priority == desired {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	patch := client.MergeFrom(env.DeepCopy())
	env.Spec.Lifecycle.Priority = desired
	if err := s.client.Patch(r.Context(), env, patch); err != nil {
		jsonError(w, "patch failed: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ── helpers ────────────────────────────────────────────────────────────────────

func (s *Server) fetch(ctx context.Context, name string) (*v1alpha1.Environment, error) {
	var env v1alpha1.Environment
	err := s.client.Get(ctx, types.NamespacedName{Name: name}, &env)
	return &env, err
}

func writeClientError(w http.ResponseWriter, err error) {
	if apierrors.IsNotFound(err) {
		jsonError(w, "environment not found", http.StatusNotFound)
		return
	}
	jsonError(w, "internal error: "+err.Error(), http.StatusInternalServerError)
}

// ── response shapes ───────────────────────────────────────────────────────────

type envSummary struct {
	Name       string                  `json:"name"`
	State      v1alpha1.LifecycleState `json:"state"`
	Repository string                  `json:"repository"`
	PR         int                     `json:"pullRequest"`
	Owner      string                  `json:"owner"`
	Priority   string                  `json:"priority,omitempty"`
	Namespace  string                  `json:"namespace,omitempty"`
	CreatedAt  *metav1.Time            `json:"createdAt,omitempty"`
}

func envResponse(e *v1alpha1.Environment) envSummary {
	return envSummary{
		Name:       e.Name,
		State:      e.Status.LifecycleState,
		Repository: e.Spec.Repository,
		PR:         e.Spec.PullRequest,
		Owner:      e.Spec.Owner,
		Priority:   e.Spec.Lifecycle.Priority,
		Namespace:  e.Status.NamespaceName,
		CreatedAt:  &e.CreationTimestamp,
	}
}

func envListResponse(items []v1alpha1.Environment) []envSummary {
	out := make([]envSummary, len(items))
	for i := range items {
		out[i] = envResponse(&items[i])
	}
	return out
}

func jsonOK(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func jsonError(w http.ResponseWriter, msg string, code int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
