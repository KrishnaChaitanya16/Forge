package gateway

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
	"github.com/KrishnaChaitanya16/Forge/pkg/metrics"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
)

const (
	restoreTimeout    = 60 * time.Second
	restorePollPeriod = 2 * time.Second
	activityDebounce  = 10 * time.Second
)

// envGetter abstracts cache reads so tests can inject a fake.
type envGetter interface {
	Get(ctx context.Context, name string) (*v1alpha1.Environment, error)
}

// Handler is the Forge gateway HTTP handler.
type Handler struct {
	cache         *Cache
	cacheOverride envGetter     // non-nil in tests only
	writer        client.Client // for status patches (lastActivityAt)
	sem           *RestoreSemaphore
	lock          *wakeLock
	apiURL        string // base URL of the Forge API server
	domain        string
	apiToken      string

	// debounce state — per environment last-patch time
	actMu   sync.Mutex
	actLast map[string]time.Time
}

// NewHandler constructs the gateway handler.
func NewHandler(cache *Cache, writer client.Client, sem *RestoreSemaphore, apiURL, domain, apiToken string) *Handler {
	return &Handler{
		cache:    cache,
		writer:   writer,
		sem:      sem,
		lock:     newWakeLock(),
		apiURL:   apiURL,
		domain:   domain,
		apiToken: apiToken,
		actLast:  make(map[string]time.Time),
	}
}

// ServeHTTP is the main entry point for every preview request.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	logger := log.FromContext(ctx)

	envName, err := h.parseEnvName(r.Host)
	if err != nil {
		http.Error(w, "invalid host", http.StatusNotFound)
		return
	}

	env, err := h.getEnv(ctx, envName)
	if err != nil {
		if apierrors.IsNotFound(err) {
			http.Error(w, "environment not found", http.StatusNotFound)
			return
		}
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// Drift block check — before state routing.
	if env.Spec.Drift.Policy == "block" && env.Status.Drift != nil && env.Status.Drift.Stale {
		h.serveRebaseRequired(w, env)
		metrics.RecordGatewayRequest("409")
		return
	}

	switch env.Status.LifecycleState {
	case v1alpha1.StateActive:
		h.forward(w, r, env)
		metrics.RecordGatewayRequest("proxied")

	case v1alpha1.StateProvisioning:
		h.serveWakingPage(w, "Provisioning", envName)
		metrics.RecordGatewayRequest("503")

	case v1alpha1.StateRestoring:
		h.waitForWake(ctx, w, r, env)

	case v1alpha1.StateTerminating, v1alpha1.StateTerminated:
		http.Error(w, "environment has been deleted", http.StatusGone)
		metrics.RecordGatewayRequest("410")

	case v1alpha1.StateProvisioningFailed:
		http.Error(w, "provisioning failed: "+env.Status.Message, http.StatusServiceUnavailable)
		metrics.RecordGatewayRequest("503")

	case v1alpha1.StateWarmHibernated, v1alpha1.StateDeepHibernated, v1alpha1.StateRestorationFailed:
		h.triggerOrWaitForWake(ctx, w, r, env)

	default:
		logger.Info("unhandled lifecycle state", "state", env.Status.LifecycleState)
		http.Error(w, "environment not ready", http.StatusServiceUnavailable)
		metrics.RecordGatewayRequest("503")
	}
}

// ── Wake flow ─────────────────────────────────────────────────────────────────

func (h *Handler) triggerOrWaitForWake(ctx context.Context, w http.ResponseWriter, r *http.Request, env *v1alpha1.Environment) {
	ch, owner := h.lock.acquire(env.Name)

	if !owner {
		// Another caller is already restoring — join the wait.
		h.waitOnChannel(ctx, w, r, env.Name, ch)
		return
	}

	// This caller owns the wake. Acquire a restore slot.
	if err := h.sem.Acquire(ctx); err != nil {
		h.lock.release(env.Name, err)
		if err == ErrQueueFull {
			w.Header().Set("Retry-After", "10")
			http.Error(w, "restoration queue full, retry shortly", http.StatusTooManyRequests)
			metrics.RecordGatewayRequest("429")
			return
		}
		http.Error(w, "restoration unavailable", http.StatusServiceUnavailable)
		metrics.RecordGatewayRequest("503")
		return
	}

	// Use an independent context — not the request context. If this caller
	// navigates away, the restore must continue for the other waiters.
	restoreCtx, cancel := context.WithTimeout(context.Background(), restoreTimeout)
	wakeStart := time.Now()
	go func() {
		defer cancel()
		defer h.sem.Release()
		defer func() { metrics.SetWakeQueueDepth(h.sem.PendingCount()) }()

		restoreErr := h.callRestoreAPI(restoreCtx, env.Name, "reactive")
		if restoreErr == nil {
			restoreErr = h.pollUntilActive(restoreCtx, env.Name)
		}
		if restoreErr == nil {
			metrics.RecordWakeDuration(time.Since(wakeStart))
			metrics.RecordGatewayRequest("woken")
		}
		h.lock.release(env.Name, restoreErr)
	}()

	// Now wait for the channel this caller created.
	h.waitOnChannel(ctx, w, r, env.Name, ch)
}

func (h *Handler) waitForWake(ctx context.Context, w http.ResponseWriter, r *http.Request, env *v1alpha1.Environment) {
	ch, owner := h.lock.acquire(env.Name)
	if owner {
		// Environment is RESTORING but no goroutine owns the lock — orphaned state.
		// Poll directly.
		go func() {
			restoreCtx, cancel := context.WithTimeout(context.Background(), restoreTimeout)
			defer cancel()
			err := h.pollUntilActive(restoreCtx, env.Name)
			h.lock.release(env.Name, err)
		}()
	}
	h.waitOnChannel(ctx, w, r, env.Name, ch)
}

func (h *Handler) waitOnChannel(ctx context.Context, w http.ResponseWriter, r *http.Request, envName string, ch chan error) {
	select {
	case err, ok := <-ch:
		if ok && err != nil {
			http.Error(w, "restoration failed: "+err.Error(), http.StatusServiceUnavailable)
			return
		}
		// Wake succeeded — re-fetch and forward.
		env, err := h.getEnv(ctx, envName)
		if err != nil || env.Status.LifecycleState != v1alpha1.StateActive {
			http.Error(w, "environment not ready after restore", http.StatusServiceUnavailable)
			return
		}
		h.forward(w, r, env)
	case <-ctx.Done():
		http.Error(w, "client disconnected", http.StatusServiceUnavailable)
	}
}

// ── Restore API call ──────────────────────────────────────────────────────────

func (h *Handler) callRestoreAPI(ctx context.Context, envName, trigger string) error {
	url := fmt.Sprintf("%s/api/v1/environments/%s/restore", h.apiURL, envName)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(`{"trigger":"`+trigger+`"}`))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if h.apiToken != "" {
		req.Header.Set("Authorization", "Bearer "+h.apiToken)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("restore API call: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("restore API returned %d: %s", resp.StatusCode, body)
	}
	return nil
}

func (h *Handler) pollUntilActive(ctx context.Context, envName string) error {
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("timeout waiting for environment %q to become active", envName)
		case <-time.After(restorePollPeriod):
			env, err := h.getEnv(ctx, envName)
			if err != nil {
				continue
			}
			switch env.Status.LifecycleState {
			case v1alpha1.StateActive:
				return nil
			case v1alpha1.StateProvisioningFailed, v1alpha1.StateRestorationFailed, v1alpha1.StateTerminated:
				return fmt.Errorf("environment entered terminal state %q", env.Status.LifecycleState)
			}
		}
	}
}

// ── Forward and banner injection ──────────────────────────────────────────────

// appServiceHost is the in-cluster address of an environment's app Service. The
// operator names that Service after the environment and exposes it on port 80, so
// no port is needed. It must not be "forge-gateway.<ns>": that name is the
// ExternalName alias the Ingress uses, which points back at the gateway itself and
// turns every request into an infinite proxy loop.
func appServiceHost(env *v1alpha1.Environment) string {
	return fmt.Sprintf("%s.%s.svc.cluster.local", env.Name, env.Status.NamespaceName)
}

func (h *Handler) forward(w http.ResponseWriter, r *http.Request, env *v1alpha1.Environment) {
	go h.recordActivity(env)

	svcURL := &url.URL{Scheme: "http", Host: appServiceHost(env)}
	proxy := httputil.NewSingleHostReverseProxy(svcURL)

	stale := env.Status.Drift != nil && env.Status.Drift.Stale && env.Spec.Drift.Policy == "warn"
	if stale {
		proxy.ModifyResponse = func(resp *http.Response) error {
			return h.injectDriftBanner(resp, env)
		}
	}

	proxy.ServeHTTP(w, r)
}

func (h *Handler) injectDriftBanner(resp *http.Response, env *v1alpha1.Environment) error {
	ct := resp.Header.Get("Content-Type")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(ct, "text/html") {
		return nil
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	resp.Body.Close()

	banner := fmt.Sprintf(
		`<div style="background:#f59e0b;color:#000;padding:8px 16px;font-family:sans-serif;font-size:14px;">⚠️ This preview is <strong>%d commits</strong> behind <code>%s</code>. Consider rebasing.</div>`,
		env.Status.Drift.CommitsBehind,
		env.Spec.BaseBranch,
	)

	var buf bytes.Buffer
	idx := bytes.Index(body, []byte("<body"))
	if idx == -1 {
		buf.WriteString(banner)
		buf.Write(body)
	} else {
		end := bytes.Index(body[idx:], []byte(">"))
		if end == -1 {
			buf.Write(body)
		} else {
			insertAt := idx + end + 1
			buf.Write(body[:insertAt])
			buf.WriteString(banner)
			buf.Write(body[insertAt:])
		}
	}

	newBody := buf.Bytes()
	resp.Body = io.NopCloser(bytes.NewReader(newBody))
	resp.ContentLength = int64(len(newBody))
	resp.Header.Set("Content-Length", strconv.Itoa(len(newBody)))
	resp.Header.Del("Content-Encoding") // banner invalidates pre-compressed body
	metrics.RecordDriftBannerInjection()
	return nil
}

// ── Activity recording ────────────────────────────────────────────────────────

func (h *Handler) recordActivity(env *v1alpha1.Environment) {
	h.actMu.Lock()
	last, ok := h.actLast[env.Name]
	if ok && time.Since(last) < activityDebounce {
		h.actMu.Unlock()
		return
	}
	h.actLast[env.Name] = time.Now()
	h.actMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	patch := client.MergeFrom(env.DeepCopy())
	now := metav1.Now()
	env.Status.LastActivityAt = &now
	if err := h.writer.Status().Patch(ctx, env, patch); err == nil {
		metrics.RecordActivityPatch()
	}
}

// ── Static pages ──────────────────────────────────────────────────────────────

var wakingTmpl = template.Must(template.New("waking").Parse(`<!DOCTYPE html>
<html><head><meta charset=utf-8><title>Waking up…</title>
<meta http-equiv="refresh" content="3">
<style>body{font-family:sans-serif;display:flex;align-items:center;justify-content:center;height:100vh;margin:0;background:#f8fafc}
.card{text-align:center;padding:2rem;border-radius:12px;background:#fff;box-shadow:0 2px 16px rgba(0,0,0,.1)}
h1{font-size:1.5rem;margin-bottom:.5rem}p{color:#64748b}</style></head>
<body><div class="card">
<h1>⏳ {{.State}}</h1>
<p>Environment <strong>{{.Name}}</strong> is starting up…</p>
<p style="font-size:.8rem;color:#94a3b8">Auto-refreshing every 3 seconds</p>
</div></body></html>`))

func (h *Handler) serveWakingPage(w http.ResponseWriter, state, envName string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
	_ = wakingTmpl.Execute(w, map[string]string{"State": state, "Name": envName})
}

var rebaseTmpl = template.Must(template.New("rebase").Parse(`<!DOCTYPE html>
<html><head><meta charset=utf-8><title>Rebase required</title>
<style>body{font-family:sans-serif;display:flex;align-items:center;justify-content:center;height:100vh;margin:0;background:#f8fafc}
.card{text-align:center;padding:2rem;border-radius:12px;background:#fff;box-shadow:0 2px 16px rgba(0,0,0,.1)}
h1{color:#ef4444}</style></head>
<body><div class="card">
<h1>🚫 Rebase Required</h1>
<p>This preview is <strong>{{.CommitsBehind}} commits</strong> behind <code>{{.BaseBranch}}</code>.</p>
<p>Rebase your branch and push to unblock this environment.</p>
</div></body></html>`))

func (h *Handler) serveRebaseRequired(w http.ResponseWriter, env *v1alpha1.Environment) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusConflict)
	data := map[string]interface{}{
		"CommitsBehind": 0,
		"BaseBranch":    env.Spec.BaseBranch,
	}
	if env.Status.Drift != nil {
		data["CommitsBehind"] = env.Status.Drift.CommitsBehind
	}
	_ = rebaseTmpl.Execute(w, data)
}

// ── Helpers ───────────────────────────────────────────────────────────────────

// getEnv reads through the cache override if set (tests), else the real cache.
func (h *Handler) getEnv(ctx context.Context, name string) (*v1alpha1.Environment, error) {
	if h.cacheOverride != nil {
		return h.cacheOverride.Get(ctx, name)
	}
	return h.cache.Get(ctx, name)
}

// parseEnvName extracts the environment name from the request hostname.
// "payments-pr-101.dev.local" → "payments-pr-101"
func (h *Handler) parseEnvName(host string) (string, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	// Strip port if present
	if idx := strings.LastIndex(host, ":"); idx != -1 {
		host = host[:idx]
	}
	if !strings.HasSuffix(host, "."+h.domain) {
		return "", fmt.Errorf("host %q does not match domain %q", host, h.domain)
	}
	name := strings.TrimSuffix(host, "."+h.domain)
	if name == "" {
		return "", fmt.Errorf("empty environment name in host %q", host)
	}
	return name, nil
}

// HealthHandler returns 200 for liveness/readiness probes.
func HealthHandler(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
}
