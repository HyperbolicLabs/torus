// Package submit posts a submission to a torus results API.
package submit

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/HyperbolicLabs/torus/internal/auth"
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
	// result later without an account. Submissions made with an account
	// token get none: the account owns them.
	ManageToken string `json:"manageToken,omitempty"`
	// Owner is the account that owns the result, set when the submission
	// carried an account token the site accepted.
	Owner *auth.Owner `json:"owner,omitempty"`
}

// ErrUnauthorized is returned when the site rejects the submission's token
// (expired, revoked or unknown).
var ErrUnauthorized = errors.New("the site rejected the account token")

// gzipAbove is the document size past which Post compresses it. Documents
// that size come from multi-node runs, whose hosts repeat each other, and
// compress many times over. Smaller ones go as they are, which every
// server version accepts.
const gzipAbove = 1 << 20

func gzipped(b []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(b); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Post sends s to endpoint. token is optional: with an account token the
// account owns the result; without one the submission is anonymous (rate
// limited, deletable with the returned manage token). Post never retries
// without the token: a rejected token is ErrUnauthorized.
func Post(ctx context.Context, endpoint, token, userAgent string, s *v1alpha1.Submission) (*Response, error) {
	// Check what servers check, so a result outside the limits fails here
	// with the reason rather than as a rejected upload.
	if err := s.Validate(v1alpha1.DefaultLimits); err != nil {
		return nil, fmt.Errorf("result can't be submitted:\n%w", err)
	}
	if err := v1alpha1.ValidateLabels(s.Metadata.Labels); err != nil {
		return nil, fmt.Errorf("result can't be submitted: %w", err)
	}
	body, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	if len(body) > v1alpha1.DefaultLimits.MaxDocumentBytes {
		return nil, fmt.Errorf("result can't be submitted: %d bytes, at most %d", len(body), v1alpha1.DefaultLimits.MaxDocumentBytes)
	}
	encoding := ""
	if len(body) > gzipAbove {
		if body, err = gzipped(body); err != nil {
			return nil, err
		}
		encoding = "gzip"
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if encoding != "" {
		req.Header.Set("Content-Encoding", encoding)
	}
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
	if resp.StatusCode == http.StatusUnauthorized && token != "" {
		return nil, fmt.Errorf("submit: %s: %w", resp.Status, ErrUnauthorized)
	}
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
