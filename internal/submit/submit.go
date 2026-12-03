// Package submit posts a submission to a torus results API.
package submit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
)

// Response is what the API returns for an accepted submission. Anonymous
// submissions always get a private, shareable URL even while they are held
// back from the public list.
type Response struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Status string `json:"status"` // listed, unranked, quarantined; may grow
	// Notes say why an unranked result is not on the public list.
	Notes []string `json:"notes,omitempty"`
	// ManageToken is returned once and lets the submitter delete the
	// result later without an account.
	ManageToken string `json:"manageToken,omitempty"`
}

// Post sends s to endpoint. token is optional: anonymous submissions are
// accepted but rate limited.
func Post(ctx context.Context, endpoint, token, userAgent string, s *v1alpha1.Submission) (*Response, error) {
	body, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("submit: %s: %s", resp.Status, bytes.TrimSpace(b))
	}
	var r Response
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("submit: decode response: %w", err)
	}
	return &r, nil
}

// Receipt is what the CLI keeps locally for each submission.
type Receipt struct {
	ID          string    `json:"id"`
	URL         string    `json:"url"`
	ManageToken string    `json:"manageToken"`
	SubmittedAt time.Time `json:"submittedAt"`
}

// SaveReceipt appends r to receipts.jsonl in dir with owner-only
// permissions, so the submitter can delete the result later.
func SaveReceipt(dir string, r Receipt) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "receipts.jsonl")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return path, json.NewEncoder(f).Encode(r)
}
