-- unranked: plausible but not a comparable measurement (one GPU, no known
-- bound, ...); reachable by link, never listed, with public notes saying why.
-- rules_version: the version of the server's rules that last classified the
-- submission. The server reclassifies older rows when its rules change.
ALTER TABLE submissions
    DROP CONSTRAINT submissions_status_check,
    ADD CONSTRAINT submissions_status_check
        CHECK (status IN ('listed', 'unranked', 'quarantined', 'hidden')),
    ADD COLUMN notes jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN rules_version int NOT NULL DEFAULT 0;

CREATE INDEX submissions_rules_version ON submissions (rules_version, id);
