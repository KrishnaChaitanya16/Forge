package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func scheme() *runtime.Scheme {
	s := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(s)
	_ = v1alpha1.AddToScheme(s)
	return s
}

func makeEnv(name, state string) *v1alpha1.Environment {
	return &v1alpha1.Environment{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: v1alpha1.EnvironmentSpec{
			Repository:  "payments",
			PullRequest: 42,
			Owner:       "alice",
			Image:       v1alpha1.ImageSpec{Repository: "payments", Tag: "pr-42"},
			Lifecycle:   v1alpha1.LifecyclePolicy{Priority: "normal"},
		},
		Status: v1alpha1.EnvironmentStatus{
			LifecycleState: v1alpha1.LifecycleState(state),
			NamespaceName:  "preview-payments-pr-42",
		},
	}
}

func newServer(envs ...*v1alpha1.Environment) (*Server, http.Handler) {
	objs := make([]runtime.Object, len(envs))
	for i, e := range envs {
		objs[i] = e
	}
	c := fake.NewClientBuilder().
		WithScheme(scheme()).
		WithStatusSubresource(&v1alpha1.Environment{}).
		WithRuntimeObjects(objs...).
		Build()
	srv := New(c)
	return srv, srv.Handler()
}

func do(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reqBody *bytes.Reader
	if body != "" {
		reqBody = bytes.NewReader([]byte(body))
	} else {
		reqBody = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reqBody)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// ── list ──────────────────────────────────────────────────────────────────────

func TestList_Empty(t *testing.T) {
	_, h := newServer()
	rec := do(t, h, http.MethodGet, "/api/v1/environments", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var items []envSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &items); err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Errorf("expected empty list, got %d items", len(items))
	}
}

func TestList_ReturnsAll(t *testing.T) {
	_, h := newServer(makeEnv("env-a", "ACTIVE"), makeEnv("env-b", "WARM_HIBERNATED"))
	rec := do(t, h, http.MethodGet, "/api/v1/environments", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var items []envSummary
	_ = json.Unmarshal(rec.Body.Bytes(), &items)
	if len(items) != 2 {
		t.Errorf("expected 2 items, got %d", len(items))
	}
}

// ── get ───────────────────────────────────────────────────────────────────────

func TestGet_Found(t *testing.T) {
	_, h := newServer(makeEnv("payments-pr-42", "ACTIVE"))
	rec := do(t, h, http.MethodGet, "/api/v1/environments/payments-pr-42", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var env envSummary
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.Name != "payments-pr-42" {
		t.Errorf("unexpected name %q", env.Name)
	}
	if env.State != v1alpha1.StateActive {
		t.Errorf("unexpected state %q", env.State)
	}
}

// The dashboard renders from this one response, so it must carry the image,
// preview URL, activity time and drift state, not just the summary fields.
func TestGet_IncludesFieldsTheDashboardShows(t *testing.T) {
	now := metav1.Now()
	env := makeEnv("payments-pr-42", "ACTIVE")
	env.Spec.Drift.Policy = "warn"
	env.Status.PreviewURL = "payments-pr-42.dev.local"
	env.Status.LastActivityAt = &now
	env.Status.Message = "environment ready"
	env.Status.Drift = &v1alpha1.DriftStatus{Stale: true, CommitsBehind: 7}

	_, h := newServer(env)
	rec := do(t, h, http.MethodGet, "/api/v1/environments/payments-pr-42", "")
	var got envSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Image == nil || got.Image.Repository != "payments" || got.Image.Tag != "pr-42" {
		t.Errorf("image = %+v", got.Image)
	}
	if got.PreviewURL != "payments-pr-42.dev.local" {
		t.Errorf("previewURL = %q", got.PreviewURL)
	}
	if got.LastActivityAt == nil {
		t.Error("lastActivityAt missing")
	}
	if got.Drift == nil || !got.Drift.Stale || got.Drift.CommitsBehind != 7 || got.Drift.Policy != "warn" {
		t.Errorf("drift = %+v", got.Drift)
	}
}

func TestGet_OmitsDriftBeforeTheFirstCheck(t *testing.T) {
	_, h := newServer(makeEnv("payments-pr-42", "ACTIVE"))
	rec := do(t, h, http.MethodGet, "/api/v1/environments/payments-pr-42", "")
	if strings.Contains(rec.Body.String(), `"drift"`) {
		t.Errorf("drift should be absent before any drift check: %s", rec.Body.String())
	}
}

func TestGet_NotFound(t *testing.T) {
	_, h := newServer()
	rec := do(t, h, http.MethodGet, "/api/v1/environments/no-such", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", rec.Code)
	}
}

// ── delete ────────────────────────────────────────────────────────────────────

func TestDelete_Found(t *testing.T) {
	_, h := newServer(makeEnv("payments-pr-42", "ACTIVE"))
	rec := do(t, h, http.MethodDelete, "/api/v1/environments/payments-pr-42", "")
	if rec.Code != http.StatusNoContent {
		t.Errorf("expected 204, got %d", rec.Code)
	}
}

func TestDelete_NotFound(t *testing.T) {
	_, h := newServer()
	rec := do(t, h, http.MethodDelete, "/api/v1/environments/no-such", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", rec.Code)
	}
}

// ── restore ───────────────────────────────────────────────────────────────────

func TestRestore_HibernatedEnv_Returns202(t *testing.T) {
	srv, h := newServer(makeEnv("payments-pr-42", "WARM_HIBERNATED"))
	rec := do(t, h, http.MethodPost, "/api/v1/environments/payments-pr-42/restore",
		`{"trigger":"reactive"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", rec.Code, rec.Body.String())
	}
	// Verify state was patched to RESTORING.
	var env v1alpha1.Environment
	_ = srv.client.Get(context.Background(), nn("payments-pr-42"), &env)
	if env.Status.LifecycleState != v1alpha1.StateRestoring {
		t.Errorf("expected RESTORING, got %q", env.Status.LifecycleState)
	}
	if env.Status.RestorationTrigger != "reactive" {
		t.Errorf("expected trigger=reactive, got %q", env.Status.RestorationTrigger)
	}
}

func TestRestore_AlreadyActive_Returns202WithoutPatch(t *testing.T) {
	_, h := newServer(makeEnv("payments-pr-42", "ACTIVE"))
	rec := do(t, h, http.MethodPost, "/api/v1/environments/payments-pr-42/restore",
		`{"trigger":"manual"}`)
	if rec.Code != http.StatusAccepted {
		t.Errorf("expected 202, got %d", rec.Code)
	}
}

func TestRestore_Terminating_Returns410(t *testing.T) {
	_, h := newServer(makeEnv("payments-pr-42", "TERMINATING"))
	rec := do(t, h, http.MethodPost, "/api/v1/environments/payments-pr-42/restore",
		`{"trigger":"manual"}`)
	if rec.Code != http.StatusGone {
		t.Errorf("expected 410, got %d", rec.Code)
	}
}

func TestRestore_NotFound(t *testing.T) {
	_, h := newServer()
	rec := do(t, h, http.MethodPost, "/api/v1/environments/no-such/restore",
		`{"trigger":"manual"}`)
	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", rec.Code)
	}
}

func TestRestore_InvalidBody(t *testing.T) {
	_, h := newServer(makeEnv("payments-pr-42", "WARM_HIBERNATED"))
	rec := do(t, h, http.MethodPost, "/api/v1/environments/payments-pr-42/restore", "{bad json")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

// ── pin / unpin ───────────────────────────────────────────────────────────────

func TestPin_SetsPriority(t *testing.T) {
	srv, h := newServer(makeEnv("payments-pr-42", "ACTIVE"))
	rec := do(t, h, http.MethodPost, "/api/v1/environments/payments-pr-42/pin", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", rec.Code, rec.Body.String())
	}
	var env v1alpha1.Environment
	_ = srv.client.Get(context.Background(), nn("payments-pr-42"), &env)
	if env.Spec.Lifecycle.Priority != "pinned" {
		t.Errorf("expected pinned, got %q", env.Spec.Lifecycle.Priority)
	}
}

func TestUnpin_RestoresPriority(t *testing.T) {
	env := makeEnv("payments-pr-42", "ACTIVE")
	env.Spec.Lifecycle.Priority = "pinned"
	srv, h := newServer(env)
	rec := do(t, h, http.MethodDelete, "/api/v1/environments/payments-pr-42/pin", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", rec.Code)
	}
	var updated v1alpha1.Environment
	_ = srv.client.Get(context.Background(), nn("payments-pr-42"), &updated)
	if updated.Spec.Lifecycle.Priority != "normal" {
		t.Errorf("expected normal, got %q", updated.Spec.Lifecycle.Priority)
	}
}

// ── method not allowed ────────────────────────────────────────────────────────

func TestMethodNotAllowed(t *testing.T) {
	_, h := newServer()
	rec := do(t, h, http.MethodPost, "/api/v1/environments", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected 405, got %d", rec.Code)
	}
}

// ── content type ─────────────────────────────────────────────────────────────

func TestList_ContentType(t *testing.T) {
	_, h := newServer()
	rec := do(t, h, http.MethodGet, "/api/v1/environments", "")
	ct := rec.Header().Get("Content-Type")
	if !strings.HasPrefix(ct, "application/json") {
		t.Errorf("expected application/json, got %q", ct)
	}
}

// ── helpers ───────────────────────────────────────────────────────────────────

func nn(name string) types.NamespacedName {
	return types.NamespacedName{Name: name}
}

func TestRestore_DeepHibernated_Returns202(t *testing.T) {
	_, h := newServer(makeEnv("payments-pr-42", "DEEP_HIBERNATED"))
	rec := do(t, h, http.MethodPost, "/api/v1/environments/payments-pr-42/restore",
		`{"trigger":"predictive"}`)
	if rec.Code != http.StatusAccepted {
		t.Errorf("expected 202, got %d", rec.Code)
	}
}

func TestRestore_RestorationFailed_CanBeRetried(t *testing.T) {
	srv, h := newServer(makeEnv("payments-pr-42", "RESTORATION_FAILED"))
	rec := do(t, h, http.MethodPost, "/api/v1/environments/payments-pr-42/restore",
		`{"trigger":"manual"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", rec.Code)
	}
	var env v1alpha1.Environment
	_ = srv.client.Get(context.Background(), nn("payments-pr-42"), &env)
	if env.Status.LifecycleState != v1alpha1.StateRestoring {
		t.Errorf("expected RESTORING, got %q", env.Status.LifecycleState)
	}
}

func TestRestore_EmptyTrigger_DefaultsToManual(t *testing.T) {
	srv, h := newServer(makeEnv("payments-pr-42", "WARM_HIBERNATED"))
	rec := do(t, h, http.MethodPost, "/api/v1/environments/payments-pr-42/restore", `{}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", rec.Code)
	}
	var env v1alpha1.Environment
	_ = srv.client.Get(context.Background(), nn("payments-pr-42"), &env)
	if env.Status.RestorationTrigger != "manual" {
		t.Errorf("expected trigger=manual, got %q", env.Status.RestorationTrigger)
	}
}

func TestPin_AlreadyPinned_IsIdempotent(t *testing.T) {
	env := makeEnv("payments-pr-42", "ACTIVE")
	env.Spec.Lifecycle.Priority = "pinned"
	_, h := newServer(env)
	rec := do(t, h, http.MethodPost, "/api/v1/environments/payments-pr-42/pin", "")
	if rec.Code != http.StatusNoContent {
		t.Errorf("expected 204, got %d", rec.Code)
	}
}

func TestGet_ResponseFields(t *testing.T) {
	_, h := newServer(makeEnv("payments-pr-42", "ACTIVE"))
	rec := do(t, h, http.MethodGet, "/api/v1/environments/payments-pr-42", "")
	var env envSummary
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.Repository != "payments" {
		t.Errorf("unexpected repository %q", env.Repository)
	}
	if env.PR != 42 {
		t.Errorf("unexpected PR %d", env.PR)
	}
	if env.Owner != "alice" {
		t.Errorf("unexpected owner %q", env.Owner)
	}
}

func TestRestore_Terminated_Returns410(t *testing.T) {
	_, h := newServer(makeEnv("payments-pr-42", "TERMINATED"))
	rec := do(t, h, http.MethodPost, "/api/v1/environments/payments-pr-42/restore",
		`{"trigger":"manual"}`)
	if rec.Code != http.StatusGone {
		t.Errorf("expected 410, got %d", rec.Code)
	}
}

func TestRestore_Restoring_Returns202WithoutPatch(t *testing.T) {
	_, h := newServer(makeEnv("payments-pr-42", "RESTORING"))
	rec := do(t, h, http.MethodPost, "/api/v1/environments/payments-pr-42/restore",
		`{"trigger":"manual"}`)
	if rec.Code != http.StatusAccepted {
		t.Errorf("expected 202, got %d", rec.Code)
	}
}

func TestHealthz_ReturnsOK(t *testing.T) {
	_, h := newServer()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz = %d, want 200; the Helm chart probes this path", rec.Code)
	}
}
