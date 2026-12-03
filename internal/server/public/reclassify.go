package public

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/HyperbolicLabs/torus/internal/store"
	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
)

// classify runs the rules on a stored document. Submissions and
// reclassification both classify the stored document, so a stored verdict
// is always what the current rules say about what is stored.
func classify(payload []byte) (analysis, error) {
	var s v1alpha1.Submission
	if err := json.Unmarshal(payload, &s); err != nil {
		return analysis{}, err
	}
	if len(s.Hosts) == 0 || len(s.Hosts[0].GPUs) == 0 {
		return analysis{}, fmt.Errorf("stored document has no GPUs")
	}
	return analyze(&s), nil
}

// classifyStored is classify for a stored document, with a panic reported
// as its error: one document the rules can't handle is skipped like one
// that doesn't parse, and the rest are still reclassified.
func classifyStored(payload []byte) (a analysis, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("rules panicked: %v", p)
		}
	}()
	return classify(payload)
}

func (a analysis) classification() store.Classification {
	return store.Classification{
		Status: a.Status, SKU: a.SKU, GPUsPerNode: a.GPUsPerNode, Nodes: a.Nodes,
		AllReducePeakBusBW: a.AllReducePeak, Notes: a.Notes, CheckFailures: a.Reasons,
		RulesVersion: rulesVersion,
	}
}

const reclassifyBatch = 100

// Reclassify runs the current rules on every stored submission classified
// by older rules that no operator has acted on, and returns how many it
// updated. It is idempotent and safe to run from every replica at once.
func Reclassify(ctx context.Context, st store.Classifier, log *slog.Logger) (int, error) {
	n, after := 0, ""
	for {
		batch, err := st.Stale(ctx, rulesVersion, after, reclassifyBatch)
		if err != nil {
			return n, err
		}
		for _, s := range batch {
			after = s.ID
			a, err := classifyStored(s.Payload)
			if err != nil {
				// A document that passed validation once and no longer
				// parses is an operator matter; leave it for them.
				log.Error("reclassify: stored document", "id", s.ID, "err", err)
				continue
			}
			before, updated, err := st.Reclassify(ctx, s.ID, a.classification())
			if err != nil {
				return n, err
			}
			if updated {
				n++
				if before != a.Status {
					log.Info("reclassified", "id", s.ID, "from", before, "to", a.Status,
						"rules_version", rulesVersion, "notes", a.Notes, "check_failures", a.Reasons)
				}
			}
		}
		if len(batch) < reclassifyBatch {
			return n, nil
		}
	}
}

// RunReclassifier reclassifies now and then every interval until ctx ends.
// Repeating covers rows written by older replicas during a rolling deploy.
func RunReclassifier(ctx context.Context, st store.Classifier, log *slog.Logger, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if n, err := Reclassify(ctx, st, log); err != nil && ctx.Err() == nil {
			log.Error("reclassify", "err", err)
		} else if n > 0 {
			log.Info("reclassify done", "updated", n, "rules_version", rulesVersion)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
