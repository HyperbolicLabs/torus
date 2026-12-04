// Package store persists submissions.
//
// Data is split in two: public columns (table submissions) and operator-only
// columns (table submission_private). The Public interface never returns
// private columns; only the Admin interface does. The public listener is
// handed a Public, so it can't read private data even by mistake.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Submission statuses.
const (
	StatusListed      = "listed"      // on the public list
	StatusUnranked    = "unranked"    // not a comparable measurement; reachable by link only, with public notes
	StatusQuarantined = "quarantined" // failed an auto-check; reachable by link only
	StatusHidden      = "hidden"      // hidden by an operator; not served
)

// ValidStatus reports whether s is a known status.
func ValidStatus(s string) bool {
	switch s {
	case StatusListed, StatusUnranked, StatusQuarantined, StatusHidden:
		return true
	}
	return false
}

// Errors returned by stores.
var (
	ErrNotFound  = errors.New("store: not found")
	ErrGone      = errors.New("store: deleted")
	ErrForbidden = errors.New("store: manage token does not match")
)

// Summary holds the public columns of a submission. Optional columns use
// their zero value for NULL.
type Summary struct {
	ID                 string
	ReceivedAt         time.Time
	Status             string
	SKU                string
	GPUsPerNode        int
	Nodes              int
	HostDigest         string // server re-keyed
	FabricDigest       string // server re-keyed
	NCCLVersion        string
	Driver             string
	CPUModel           string // display name; empty when the submitter hid it
	CPUSockets         int
	CPUCores           int     // physical cores across all sockets
	MemoryBytes        int64   // 0 when the submitter hid it
	AllReducePeakBusBW float64 // GB/s, recomputed by the server from rows
	// Virtualized is systemd-detect-virt's answer, lowercased: "kvm",
	// "none" (bare metal), "docker", …; empty when the client didn't say.
	Virtualized string
}

// Result is a Summary plus the stored document: redacted, with every
// digest re-keyed by the server.
type Result struct {
	Summary
	// Notes are the public reasons an unranked result is not listed.
	Notes   []string
	Payload json.RawMessage
}

// Private holds the operator-only columns of a submission.
type Private struct {
	ManageTokenHash string // never returned by reads
	CheckFailures   []string
	// PrivateDigests maps each public digest ID to HMAC(root pepper, client
	// digest), so public IDs can be recomputed when the display key rotates.
	PrivateDigests map[string]string
}

// NewSubmission is everything written for one submission.
type NewSubmission struct {
	Result
	PayloadDigest string
	Private       Private
	// RulesVersion is the version of the server's rules that classified it.
	RulesVersion int
}

// Classification is what the server's rules decide about a stored
// document. Everything in it is derived from the payload.
type Classification struct {
	Status             string // listed, unranked or quarantined
	SKU                string
	GPUsPerNode        int
	Nodes              int
	AllReducePeakBusBW float64
	Notes              []string // public
	CheckFailures      []string // operator-only
	RulesVersion       int
}

// Stored is a submission's id and stored document.
type Stored struct {
	ID      string
	Payload []byte
}

// AdminRecord is the operator view of a submission.
type AdminRecord struct {
	Result        // Payload is only set by AdminGet
	PayloadDigest string
	Private       Private // ManageTokenHash left empty
	RulesVersion  int
}

// ListFilter selects listed submissions, newest first.
type ListFilter struct {
	// Every filter is optional; the zero value matches everything.
	SKU            string
	Nodes          int
	CPU            string // exact Summary.CPUModel
	MinMemoryBytes int64
	Sort           Sort
	Limit          int
}

// Sort orders a list.
type Sort string

// List orders. The zero value is SortNewest.
const (
	SortNewest Sort = ""
	SortBusBW  Sort = "busbw" // all_reduce peak, highest first
)

// Page is one page of a list and the number of results matching its filter.
type Page struct {
	Items []Summary
	// Total counts the listed results matching the filter, up to
	// MaxPageTotal: counting stops there, so the cost of a list request
	// doesn't grow with the table. More says there are more than that.
	Total int
	More  bool
}

// MaxPageTotal caps Page.Total.
const MaxPageTotal = 10000

// SKUCount is the number of listed submissions for one SKU.
type SKUCount struct {
	SKU   string
	Count int
}

// Public is what the internet-facing listener may do.
type Public interface {
	// Create stores s. If a submission with the same PayloadDigest exists,
	// it returns that submission's id and status with created=false and
	// changes nothing: in particular its manage token stays the one issued
	// first, so holding a copy of a document never grants control of it.
	// A document whose submission was deleted is refused with ErrGone, so a
	// deletion can't be undone by posting the document again.
	Create(ctx context.Context, s *NewSubmission) (id, status string, created bool, err error)
	// Get returns a listed or quarantined submission; ErrGone if deleted.
	Get(ctx context.Context, id string) (*Result, error)
	// List returns listed submissions only.
	List(ctx context.Context, f ListFilter) (Page, error)
	// CPUs returns the CPU names of listed submissions that share one,
	// most common first.
	CPUs(ctx context.Context) ([]string, error)
	// SKUs counts listed submissions per SKU.
	SKUs(ctx context.Context) ([]SKUCount, error)
	// Rank compares busbw against the all_reduce peaks of listed results
	// with the same SKU, GPUs per node and node count (bus bandwidth depends
	// on the topology, not only the GPU), excluding excludeID. It returns
	// how many are <= busbw and how many there are in total.
	Rank(ctx context.Context, sku string, gpusPerNode, nodes int, busbw float64, excludeID string) (atOrBelow, total int, err error)
	// DeleteByOwner deletes a submission whose manage token hashes to
	// tokenHash, leaving a tombstone.
	DeleteByOwner(ctx context.Context, id, tokenHash string) error
	Ping(ctx context.Context) error
}

// Admin is what the operator-only listener may do. Every mutation is
// recorded in admin_actions.
type Admin interface {
	AdminList(ctx context.Context, status string, limit int) ([]AdminRecord, error)
	AdminGet(ctx context.Context, id string) (*AdminRecord, error)
	SetStatus(ctx context.Context, id, status, actor, reason string) error
	AdminDelete(ctx context.Context, id, actor, reason string) error
}

// Classifier lets the server reclassify stored submissions when its rules
// change. Submissions an operator has acted on keep the operator's decision.
type Classifier interface {
	// Stale returns up to limit submissions with ids after afterID, in id
	// order, that were classified by rules older than version and that no
	// operator has acted on.
	Stale(ctx context.Context, version int, afterID string, limit int) ([]Stored, error)
	// Reclassify stores c for id if id is still stale for c.RulesVersion and
	// no operator has acted on it; status changes are recorded in
	// admin_actions as actor ActorRules. It reports the status before.
	Reclassify(ctx context.Context, id string, c Classification) (before string, updated bool, err error)
}

// Store is implemented by Postgres and Memory.
type Store interface {
	Public
	Admin
	Classifier
}

// ActorOwner is the tombstone actor for deletions by the submitter.
const ActorOwner = "owner"

// ActorRules is the admin_actions actor for status changes made by the
// server's rules when it reclassifies a stored submission.
const ActorRules = "rules"
