-- Deleting a submission remembers its document's digest, so posting the
-- same document again can't bring it back. Rows deleted before this
-- migration have no digest.
ALTER TABLE tombstones ADD COLUMN payload_digest text;
CREATE INDEX tombstones_payload_digest ON tombstones (payload_digest) WHERE payload_digest IS NOT NULL;

-- The reclassifier skips submissions an operator acted on, checking
-- admin_actions per submission.
CREATE INDEX admin_actions_submission_id ON admin_actions (submission_id);

-- Public reads touch listed rows only: ranking (sku, nodes, peak) and the
-- list sorted by peak.
CREATE INDEX submissions_listed_rank ON submissions (sku, nodes, all_reduce_peak_busbw) WHERE status = 'listed';
CREATE INDEX submissions_listed_busbw ON submissions (all_reduce_peak_busbw DESC NULLS LAST, received_at DESC, id)
    WHERE status = 'listed';
