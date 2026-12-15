package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
	"github.com/KrishnaChaitanya16/Forge/pkg/metrics"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
)

const maxBodyBytes = 10 << 20 // 10 MiB

// Handler receives GitHub webhook events and:
//  1. Updates headSHA on push events.
//  2. Triggers predictive wake-up for PR activity signals.
//  3. Updates drift status when the base branch advances.
type Handler struct {
	client        client.Client
	drift         *DriftChecker
	webhookSecret string
}

// NewHandler constructs the webhook handler.
func NewHandler(c client.Client, drift *DriftChecker, webhookSecret string) *Handler {
	return &Handler{client: c, drift: drift, webhookSecret: webhookSecret}
}

// ServeHTTP handles POST /webhook/github.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes))
	if err != nil {
		http.Error(w, "read body", http.StatusBadRequest)
		return
	}

	if h.webhookSecret != "" {
		if !verifySignature(body, r.Header.Get("X-Hub-Signature-256"), h.webhookSecret) {
			metrics.RecordWebhookSignatureError()
			http.Error(w, "invalid signature", http.StatusUnauthorized)
			return
		}
	}

	eventType := r.Header.Get("X-GitHub-Event")
	metrics.RecordWebhookEvent(eventType)
	logger := log.FromContext(r.Context()).WithValues("event", eventType)

	var handleErr error
	switch eventType {
	case eventPush:
		var ev pushEvent
		if err := json.Unmarshal(body, &ev); err == nil {
			handleErr = h.onPush(r.Context(), ev)
		}
	case eventPullRequest:
		var ev prEvent
		if err := json.Unmarshal(body, &ev); err == nil {
			handleErr = h.onPullRequest(r.Context(), ev)
		}
	case eventPullRequestReview:
		var ev reviewEvent
		if err := json.Unmarshal(body, &ev); err == nil {
			handleErr = h.onPRReview(r.Context(), ev)
		}
	case eventCheckSuite:
		var ev checkSuiteEvent
		if err := json.Unmarshal(body, &ev); err == nil {
			handleErr = h.onCheckSuite(r.Context(), ev)
		}
	case eventWorkflowRun:
		var ev workflowRunEvent
		if err := json.Unmarshal(body, &ev); err == nil {
			handleErr = h.onWorkflowRun(r.Context(), ev)
		}
	default:
		// Unrecognised event — accept and ignore.
	}

	if handleErr != nil {
		logger.Error(handleErr, "webhook handler error")
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ── event handlers ────────────────────────────────────────────────────────────

// onPush fires when a commit is pushed to ANY branch.
// If it matches a PR's head branch → update headSHA.
// If it matches a base branch → run drift check for all envs on that base.
func (h *Handler) onPush(ctx context.Context, ev pushEvent) error {
	branch := strings.TrimPrefix(ev.Ref, "refs/heads/")
	repo := ev.Repository.FullName
	logger := log.FromContext(ctx).WithValues("repo", repo, "branch", branch)

	var list v1alpha1.EnvironmentList
	if err := h.client.List(ctx, &list); err != nil {
		return fmt.Errorf("list environments: %w", err)
	}

	for i := range list.Items {
		env := &list.Items[i]
		if env.Spec.BaseRepo != repo && env.Spec.Repository != shortName(repo) {
			continue
		}

		// Push to the PR's own branch — update headSHA.
		prBranch := fmt.Sprintf("pr-%d", env.Spec.PullRequest)
		if branch == prBranch || branch == fmt.Sprintf("refs/pull/%d/head", env.Spec.PullRequest) {
			if err := h.patchHeadSHA(ctx, env, ev.After); err != nil {
				logger.Error(err, "patch headSHA", "env", env.Name)
			}
			continue
		}

		// Push to the base branch — drift check.
		if branch == env.Spec.BaseBranch && env.Spec.BaseBranch != "" {
			if err := h.runDriftCheck(ctx, env, ev.After); err != nil {
				logger.Error(err, "drift check", "env", env.Name)
			}
		}
	}
	return nil
}

func (h *Handler) onPullRequest(ctx context.Context, ev prEvent) error {
	env, err := h.findByPR(ctx, ev.Repository.FullName, ev.Number)
	if err != nil || env == nil {
		return nil // no env for this PR — ignore
	}

	// Always keep headSHA current on synchronize/opened.
	if ev.Action == "synchronize" || ev.Action == "opened" {
		_ = h.patchHeadSHA(ctx, env, ev.PullRequest.Head.SHA)
	}

	return h.maybePredictiveWake(ctx, env, eventPullRequest, ev.Action)
}

func (h *Handler) onPRReview(ctx context.Context, ev reviewEvent) error {
	env, err := h.findByPR(ctx, ev.Repository.FullName, ev.PullRequest.Number)
	if err != nil || env == nil {
		return nil
	}
	return h.maybePredictiveWake(ctx, env, eventPullRequestReview, ev.Action)
}

func (h *Handler) onCheckSuite(ctx context.Context, ev checkSuiteEvent) error {
	for _, pr := range ev.CheckSuite.PullRequests {
		env, err := h.findByPR(ctx, ev.Repository.FullName, pr.Number)
		if err != nil || env == nil {
			continue
		}
		if err := h.maybePredictiveWake(ctx, env, eventCheckSuite, ev.Action); err != nil {
			return err
		}
	}
	return nil
}

func (h *Handler) onWorkflowRun(ctx context.Context, ev workflowRunEvent) error {
	for _, pr := range ev.WorkflowRun.PullRequests {
		env, err := h.findByPR(ctx, ev.Repository.FullName, pr.Number)
		if err != nil || env == nil {
			continue
		}
		if err := h.maybePredictiveWake(ctx, env, eventWorkflowRun, ev.Action); err != nil {
			return err
		}
	}
	return nil
}

// ── predictive wake ───────────────────────────────────────────────────────────

func (h *Handler) maybePredictiveWake(ctx context.Context, env *v1alpha1.Environment, eventType, action string) error {
	if !predictiveActions[eventType][action] {
		return nil
	}
	state := env.Status.LifecycleState
	if state != v1alpha1.StateWarmHibernated && state != v1alpha1.StateDeepHibernated {
		return nil
	}

	log.FromContext(ctx).Info("predictive wake triggered",
		"env", env.Name, "event", eventType, "action", action)
	metrics.RecordPredictiveWakeTriggered(eventType)

	patch := client.MergeFrom(env.DeepCopy())
	env.Status.LifecycleState = v1alpha1.StateRestoring
	env.Status.RestorationTrigger = "predictive"
	return h.client.Status().Patch(ctx, env, patch)
}

// ── drift check ───────────────────────────────────────────────────────────────

func (h *Handler) runDriftCheck(ctx context.Context, env *v1alpha1.Environment, baseHead string) error {
	if env.Spec.Drift.Policy == "off" || env.Spec.BaseBranch == "" {
		return nil
	}
	prHead := env.Status.HeadSHA
	if prHead == "" {
		return nil
	}

	repo := env.Spec.BaseRepo
	if repo == "" {
		repo = env.Spec.Repository
	}

	result, err := h.drift.Check(ctx, repo, baseHead, prHead)

	now := metav1.Now()
	patch := client.MergeFrom(env.DeepCopy())
	if env.Status.Drift == nil {
		env.Status.Drift = &v1alpha1.DriftStatus{}
	}
	env.Status.Drift.LastCheckedAt = &now
	env.Status.Drift.BaseHead = baseHead

	if err != nil {
		env.Status.Drift.LastCheckError = err.Error()
		metrics.RecordDriftCheck("error")
	} else {
		threshold := env.Spec.Drift.CommitThreshold
		if threshold == 0 {
			threshold = 10
		}
		env.Status.Drift.CommitsBehind = result.CommitsBehind
		env.Status.Drift.BranchPoint = result.BranchPoint
		env.Status.Drift.Stale = result.CommitsBehind >= threshold
		env.Status.Drift.LastCheckError = ""
		if env.Status.Drift.Stale {
			metrics.RecordDriftCheck("stale")
		} else {
			metrics.RecordDriftCheck("clean")
		}
	}

	return h.client.Status().Patch(ctx, env, patch)
}

// ── CRD patches ───────────────────────────────────────────────────────────────

func (h *Handler) patchHeadSHA(ctx context.Context, env *v1alpha1.Environment, sha string) error {
	if env.Status.HeadSHA == sha {
		return nil
	}
	patch := client.MergeFrom(env.DeepCopy())
	env.Status.HeadSHA = sha
	if err := h.client.Status().Patch(ctx, env, patch); err != nil {
		return err
	}
	metrics.RecordHeadSHAUpdate()
	return nil
}

// ── lookup helpers ────────────────────────────────────────────────────────────

func (h *Handler) findByPR(ctx context.Context, repoFullName string, prNumber int) (*v1alpha1.Environment, error) {
	var list v1alpha1.EnvironmentList
	if err := h.client.List(ctx, &list); err != nil {
		return nil, err
	}
	short := shortName(repoFullName)
	for i := range list.Items {
		env := &list.Items[i]
		if env.Spec.PullRequest == prNumber &&
			(env.Spec.Repository == short || env.Spec.BaseRepo == repoFullName) {
			return env, nil
		}
	}
	return nil, nil
}

// shortName returns the repo name without the owner prefix.
// "team-a/payments" → "payments"
func shortName(full string) string {
	if idx := strings.LastIndex(full, "/"); idx != -1 {
		return full[idx+1:]
	}
	return full
}

// ── HMAC signature verification ───────────────────────────────────────────────

func verifySignature(body []byte, sigHeader, secret string) bool {
	const prefix = "sha256="
	if !strings.HasPrefix(sigHeader, prefix) {
		return false
	}
	got, err := hex.DecodeString(strings.TrimPrefix(sigHeader, prefix))
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expected := mac.Sum(nil)
	return hmac.Equal(got, expected)
}

// HealthHandler returns 200 for liveness/readiness probes.
func HealthHandler(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
}
