package webhook

// GitHub webhook event types that Forge acts on.
const (
	eventPush              = "push"
	eventPullRequest       = "pull_request"
	eventPullRequestReview = "pull_request_review"
	eventCheckSuite        = "check_suite"
	eventWorkflowRun       = "workflow_run"
)

// pushEvent is the payload for a "push" webhook event.
type pushEvent struct {
	Ref        string     `json:"ref"`
	After      string     `json:"after"` // new head SHA
	Repository repository `json:"repository"`
}

// prEvent is the payload for a "pull_request" webhook event.
type prEvent struct {
	Action      string      `json:"action"`
	Number      int         `json:"number"`
	PullRequest pullRequest `json:"pull_request"`
	Repository  repository  `json:"repository"`
}

// reviewEvent is the payload for a "pull_request_review" event.
type reviewEvent struct {
	Action      string      `json:"action"`
	PullRequest pullRequest `json:"pull_request"`
	Repository  repository  `json:"repository"`
}

// checkSuiteEvent is the payload for a "check_suite" event.
type checkSuiteEvent struct {
	Action     string     `json:"action"`
	CheckSuite checkSuite `json:"check_suite"`
	Repository repository `json:"repository"`
}

// workflowRunEvent is the payload for a "workflow_run" event.
type workflowRunEvent struct {
	Action      string      `json:"action"`
	WorkflowRun workflowRun `json:"workflow_run"`
	Repository  repository  `json:"repository"`
}

type pullRequest struct {
	Number int `json:"number"`
	Head   ref `json:"head"`
	Base   ref `json:"base"`
}

type ref struct {
	Ref  string     `json:"ref"`
	SHA  string     `json:"sha"`
	Repo repository `json:"repo"`
}

type repository struct {
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
}

type checkSuite struct {
	HeadSHA      string        `json:"head_sha"`
	PullRequests []pullRequest `json:"pull_requests"`
}

type workflowRun struct {
	HeadSHA      string        `json:"head_sha"`
	PullRequests []pullRequest `json:"pull_requests"`
}

// predictiveActions lists the event actions that signal imminent PR activity.
// Seeing these while the environment is hibernated triggers a predictive wake.
var predictiveActions = map[string]map[string]bool{
	eventPullRequest: {
		"review_requested": true,
		"synchronize":      true,
		"ready_for_review": true,
	},
	eventPullRequestReview: {
		"submitted": true,
	},
	eventCheckSuite: {
		"requested":   true,
		"rerequested": true,
	},
	eventWorkflowRun: {
		"requested": true,
	},
}
