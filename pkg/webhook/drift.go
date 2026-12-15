package webhook

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// DriftChecker calls the GitHub compare API to measure how far a PR branch
// has drifted behind its base branch.
type DriftChecker struct {
	httpClient *http.Client
	token      string
}

// NewDriftChecker returns a DriftChecker using the given GitHub token.
func NewDriftChecker(token string) *DriftChecker {
	return &DriftChecker{
		httpClient: &http.Client{Timeout: 10 * time.Second},
		token:      token,
	}
}

// DriftResult holds the result of a single drift check.
type DriftResult struct {
	BaseHead      string
	BranchPoint   string
	CommitsBehind int
}

// Check compares baseHead..prHead on the given repo and returns how many
// commits the PR is behind the base branch.
//
// repo is the full name, e.g. "team-a/payments".
// baseHead is the current HEAD of the base branch.
// prHead is the current HEAD of the PR branch.
func (d *DriftChecker) Check(ctx context.Context, repo, baseHead, prHead string) (*DriftResult, error) {
	// GitHub compare: base...head tells us how many commits head is BEHIND base.
	url := fmt.Sprintf("https://api.github.com/repos/%s/compare/%s...%s", repo, prHead, baseHead)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if d.token != "" {
		req.Header.Set("Authorization", "Bearer "+d.token)
	}

	resp, err := d.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github compare: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github compare returned %d", resp.StatusCode)
	}

	var payload struct {
		Status          string `json:"status"`
		BehindBy        int    `json:"behind_by"`
		MergeBaseCommit struct {
			SHA string `json:"sha"`
		} `json:"merge_base_commit"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode compare: %w", err)
	}

	return &DriftResult{
		BaseHead:      baseHead,
		BranchPoint:   payload.MergeBaseCommit.SHA,
		CommitsBehind: payload.BehindBy,
	}, nil
}
