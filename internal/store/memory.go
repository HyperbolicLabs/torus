package store

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
)

// Memory is an in-memory Store for tests.
type Memory struct {
	mu         sync.Mutex
	subs       []NewSubmission // in insertion order
	tombstones map[string]Tombstone
	// deletedDigests holds the payload digests of deleted submissions.
	deletedDigests map[string]bool
	actions        []AdminAction
}

// Tombstone records a deleted submission.
type Tombstone struct{ Actor, Reason string }

// AdminAction is one admin_actions row.
type AdminAction struct{ Actor, Action, SubmissionID, Reason string }

// NewMemory returns an empty in-memory store.
func NewMemory() *Memory {
	return &Memory{tombstones: map[string]Tombstone{}, deletedDigests: map[string]bool{}}
}

func clone(s NewSubmission) NewSubmission {
	s.Payload = slices.Clone(s.Payload)
	s.Notes = slices.Clone(s.Notes)
	s.Private.CheckFailures = slices.Clone(s.Private.CheckFailures)
	s.Private.PrivateDigests = maps.Clone(s.Private.PrivateDigests)
	return s
}

func (m *Memory) find(id string) int {
	return slices.IndexFunc(m.subs, func(s NewSubmission) bool { return s.ID == id })
}

// Create implements Public.
func (m *Memory) Create(_ context.Context, s *NewSubmission) (string, string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.deletedDigests[s.PayloadDigest] {
		return "", "", false, ErrGone
	}
	for _, e := range m.subs {
		if e.PayloadDigest == s.PayloadDigest {
			return e.ID, e.Status, false, nil
		}
	}
	m.subs = append(m.subs, clone(*s))
	return s.ID, s.Status, true, nil
}

// Get implements Public.
func (m *Memory) Get(_ context.Context, id string) (*Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.tombstones[id]; ok {
		return nil, ErrGone
	}
	i := m.find(id)
	if i < 0 || m.subs[i].Status == StatusHidden {
		return nil, ErrNotFound
	}
	r := clone(m.subs[i]).Result
	return &r, nil
}

// Submissions returns copies of everything stored, private columns
// included. Tests use it to check what was written.
func (m *Memory) Submissions() []NewSubmission {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]NewSubmission, len(m.subs))
	for i, s := range m.subs {
		out[i] = clone(s)
	}
	return out
}

// Actions returns the admin action log.
func (m *Memory) Actions() []AdminAction {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.actions)
}

// newestFirst returns subs with the given status ("" for any),
// newest first.
func (m *Memory) newestFirst(status string) []NewSubmission {
	var out []NewSubmission
	for _, s := range m.subs {
		if status == "" || s.Status == status {
			out = append(out, s)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ReceivedAt.After(out[j].ReceivedAt) })
	return out
}

// List implements Public.
func (m *Memory) List(_ context.Context, f ListFilter) (Page, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var all []Summary
	for _, s := range m.newestFirst(StatusListed) {
		switch {
		case f.SKU != "" && s.SKU != f.SKU,
			f.Nodes != 0 && s.Nodes != f.Nodes,
			f.CPU != "" && s.CPUModel != f.CPU,
			f.MinMemoryBytes != 0 && s.MemoryBytes < f.MinMemoryBytes:
			continue
		}
		all = append(all, s.Summary)
	}
	if f.Sort == SortBusBW {
		sort.SliceStable(all, func(i, j int) bool { return all[i].AllReducePeakBusBW > all[j].AllReducePeakBusBW })
	}
	pg := Page{Items: all, Total: min(len(all), MaxPageTotal), More: len(all) > MaxPageTotal}
	if f.Limit > 0 && len(all) > f.Limit {
		pg.Items = all[:f.Limit]
	}
	return pg, nil
}

// CPUs implements Public.
func (m *Memory) CPUs(_ context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	counts := map[string]int{}
	for _, s := range m.newestFirst(StatusListed) {
		if s.CPUModel != "" {
			counts[s.CPUModel]++
		}
	}
	out := make([]string, 0, len(counts))
	for k := range counts {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		if counts[out[i]] != counts[out[j]] {
			return counts[out[i]] > counts[out[j]]
		}
		return out[i] < out[j]
	})
	return out, nil
}

// SKUs implements Public.
func (m *Memory) SKUs(_ context.Context) ([]SKUCount, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	counts := map[string]int{}
	for _, s := range m.newestFirst(StatusListed) {
		counts[s.SKU]++
	}
	out := make([]SKUCount, 0, len(counts))
	for k, v := range counts {
		out = append(out, SKUCount{SKU: k, Count: v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].SKU < out[j].SKU
	})
	return out, nil
}

// Rank implements Public.
func (m *Memory) Rank(_ context.Context, sku string, gpusPerNode, nodes int, busbw float64, excludeID string) (int, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var le, total int
	for _, s := range m.newestFirst(StatusListed) {
		if s.SKU != sku || s.GPUsPerNode != gpusPerNode || s.Nodes != nodes || s.ID == excludeID || s.AllReducePeakBusBW <= 0 {
			continue
		}
		total++
		if s.AllReducePeakBusBW <= busbw {
			le++
		}
	}
	return le, total, nil
}

// DeleteByOwner implements Public.
func (m *Memory) DeleteByOwner(_ context.Context, id, tokenHash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.find(id)
	if i < 0 {
		if _, ok := m.tombstones[id]; ok {
			return ErrGone
		}
		return ErrNotFound
	}
	if m.subs[i].Private.ManageTokenHash != tokenHash {
		return ErrForbidden
	}
	m.delete(i, ActorOwner, "deleted by submitter")
	return nil
}

func (m *Memory) delete(i int, actor, reason string) {
	m.tombstones[m.subs[i].ID] = Tombstone{Actor: actor, Reason: reason}
	m.deletedDigests[m.subs[i].PayloadDigest] = true
	m.subs = slices.Delete(m.subs, i, i+1)
}

// operatorActed reports whether an operator has acted on id. Callers hold m.mu.
func (m *Memory) operatorActed(id string) bool {
	return slices.ContainsFunc(m.actions, func(a AdminAction) bool {
		return a.SubmissionID == id && a.Actor != ActorRules
	})
}

// Stale implements Classifier.
func (m *Memory) Stale(_ context.Context, version int, afterID string, limit int) ([]Stored, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Stored
	for _, s := range m.subs {
		if s.RulesVersion < version && s.ID > afterID && !m.operatorActed(s.ID) {
			out = append(out, Stored{ID: s.ID, Payload: slices.Clone(s.Payload)})
		}
	}
	slices.SortFunc(out, func(a, b Stored) int { return strings.Compare(a.ID, b.ID) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// Reclassify implements Classifier.
func (m *Memory) Reclassify(_ context.Context, id string, c Classification) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.find(id)
	if i < 0 || m.subs[i].RulesVersion >= c.RulesVersion || m.operatorActed(id) {
		return "", false, nil
	}
	s := &m.subs[i]
	before := s.Status
	s.Status, s.SKU, s.GPUsPerNode, s.Nodes = c.Status, c.SKU, c.GPUsPerNode, c.Nodes
	s.AllReducePeakBusBW, s.RulesVersion = c.AllReducePeakBusBW, c.RulesVersion
	s.Notes = slices.Clone(c.Notes)
	s.Private.CheckFailures = slices.Clone(c.CheckFailures)
	if before != c.Status {
		m.actions = append(m.actions, AdminAction{ActorRules, "status:" + c.Status, id, fmt.Sprintf("reclassified by rules v%d from %s", c.RulesVersion, before)})
	}
	return before, true, nil
}

// Ping implements Public.
func (m *Memory) Ping(context.Context) error { return nil }

func adminRecord(s NewSubmission, withPayload bool) AdminRecord {
	s = clone(s)
	s.Private.ManageTokenHash = ""
	if !withPayload {
		s.Payload = nil
	}
	return AdminRecord(s)
}

// AdminList implements Admin.
func (m *Memory) AdminList(_ context.Context, status string, limit int) ([]AdminRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []AdminRecord
	for _, s := range m.newestFirst(status) {
		if limit > 0 && len(out) >= limit {
			break
		}
		out = append(out, adminRecord(s, false))
	}
	return out, nil
}

// AdminGet implements Admin.
func (m *Memory) AdminGet(_ context.Context, id string) (*AdminRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.find(id)
	if i < 0 {
		return nil, ErrNotFound
	}
	r := adminRecord(m.subs[i], true)
	return &r, nil
}

// SetStatus implements Admin.
func (m *Memory) SetStatus(_ context.Context, id, status, actor, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.find(id)
	if i < 0 {
		return ErrNotFound
	}
	m.subs[i].Status = status
	m.actions = append(m.actions, AdminAction{actor, "status:" + status, id, reason})
	return nil
}

// AdminDelete implements Admin.
func (m *Memory) AdminDelete(_ context.Context, id, actor, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.find(id)
	if i < 0 {
		return ErrNotFound
	}
	m.delete(i, actor, reason)
	m.actions = append(m.actions, AdminAction{actor, "delete", id, reason})
	return nil
}
