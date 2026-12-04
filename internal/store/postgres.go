package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Postgres is a Store backed by PostgreSQL.
type Postgres struct {
	pool *pgxpool.Pool
	// health is a one-connection pool for Ping, so a readiness probe
	// answers whether the database is reachable, not whether the request
	// pool happens to be busy. Otherwise a burst of slow requests would
	// mark every replica unready at once.
	health *pgxpool.Pool
}

// PoolOptions tunes the connection pool. Zero values keep pgx's defaults
// and the server's settings.
type PoolOptions struct {
	// MaxConns caps the pool, so replicas stay inside the database's
	// max_connections however large their node is (pgx's default follows
	// the CPU count).
	MaxConns int32
	// StatementTimeout bounds any one statement, so a pathological request
	// can't hold a connection indefinitely. Migrations are exempt.
	StatementTimeout time.Duration
}

// OpenPostgres connects to url and applies pending migrations.
func OpenPostgres(ctx context.Context, url string, o PoolOptions) (*Postgres, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	if o.MaxConns > 0 {
		cfg.MaxConns = o.MaxConns
	}
	if o.StatementTimeout > 0 {
		cfg.ConnConfig.RuntimeParams["statement_timeout"] = strconv.FormatInt(o.StatementTimeout.Milliseconds(), 10)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	hcfg := cfg.Copy()
	hcfg.MaxConns, hcfg.MinConns = 1, 0
	health, err := pgxpool.NewWithConfig(ctx, hcfg)
	if err != nil {
		pool.Close()
		return nil, err
	}
	p := &Postgres{pool: pool, health: health}
	if err := Migrate(ctx, pool); err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

// Close releases the connection pools.
func (p *Postgres) Close() {
	p.pool.Close()
	p.health.Close()
}

// Ping implements Public.
func (p *Postgres) Ping(ctx context.Context) error { return p.health.Ping(ctx) }

// Create implements Public.
func (p *Postgres) Create(ctx context.Context, s *NewSubmission) (id, status string, created bool, err error) {
	failures, err := json.Marshal(nonNil(s.Private.CheckFailures))
	if err != nil {
		return "", "", false, err
	}
	digests, err := json.Marshal(s.Private.PrivateDigests)
	if err != nil {
		return "", "", false, err
	}
	notes, err := json.Marshal(nonNil(s.Notes))
	if err != nil {
		return "", "", false, err
	}
	err = pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		var deleted bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tombstones WHERE payload_digest = $1)`,
			s.PayloadDigest).Scan(&deleted); err != nil {
			return err
		}
		if deleted {
			return ErrGone
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO submissions (id, payload_digest, received_at, status, sku, gpus_per_node,
				nodes, host_digest, fabric_digest, nccl_version, driver, cpu_model, memory_bytes,
				all_reduce_peak_busbw, payload, cpu_sockets, cpu_cores, notes, rules_version, virtualized)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)
			ON CONFLICT (payload_digest) DO NOTHING`,
			s.ID, s.PayloadDigest, s.ReceivedAt, s.Status, s.SKU, s.GPUsPerNode,
			s.Nodes, s.HostDigest, nullString(s.FabricDigest), s.NCCLVersion, s.Driver,
			nullString(s.CPUModel), nullInt(s.MemoryBytes), nullFloat(s.AllReducePeakBusBW),
			string(s.Payload), nullInt(int64(s.CPUSockets)), nullInt(int64(s.CPUCores)), string(notes),
			s.RulesVersion, nullString(s.Virtualized))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 { // identical document already stored; change nothing
			return tx.QueryRow(ctx, `SELECT id, status FROM submissions WHERE payload_digest = $1`,
				s.PayloadDigest).Scan(&id, &status)
		}
		id, status, created = s.ID, s.Status, true
		_, err = tx.Exec(ctx, `
			INSERT INTO submission_private (id, manage_token_hash, check_failures, private_digests)
			VALUES ($1, $2, $3, $4)`,
			s.ID, s.Private.ManageTokenHash, string(failures), string(digests))
		return err
	})
	return id, status, created, err
}

// summaryCols must match scanSummary.
const summaryCols = `s.id, s.received_at, s.status, s.sku, s.gpus_per_node, s.nodes, s.host_digest,
	coalesce(s.fabric_digest, ''), s.nccl_version, s.driver, coalesce(s.cpu_model, ''),
	coalesce(s.memory_bytes, 0), coalesce(s.all_reduce_peak_busbw, 0),
	coalesce(s.cpu_sockets, 0), coalesce(s.cpu_cores, 0), coalesce(s.virtualized, '')`

func summaryDest(s *Summary) []any {
	return []any{&s.ID, &s.ReceivedAt, &s.Status, &s.SKU, &s.GPUsPerNode, &s.Nodes,
		&s.HostDigest, &s.FabricDigest, &s.NCCLVersion, &s.Driver, &s.CPUModel,
		&s.MemoryBytes, &s.AllReducePeakBusBW, &s.CPUSockets, &s.CPUCores, &s.Virtualized}
}

// Get implements Public.
func (p *Postgres) Get(ctx context.Context, id string) (*Result, error) {
	var r Result
	var payload, notes []byte
	err := p.pool.QueryRow(ctx, `SELECT `+summaryCols+`, s.notes, s.payload FROM submissions s
		WHERE s.id = $1 AND s.status <> 'hidden'`, id).Scan(append(summaryDest(&r.Summary), &notes, &payload)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, p.notFoundOrGone(ctx, id)
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(notes, &r.Notes); err != nil {
		return nil, err
	}
	r.Payload = payload
	return &r, nil
}

func (p *Postgres) notFoundOrGone(ctx context.Context, id string) error {
	var gone bool
	if err := p.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tombstones WHERE id = $1)`, id).Scan(&gone); err != nil {
		return err
	}
	if gone {
		return ErrGone
	}
	return ErrNotFound
}

// List implements Public.
func (p *Postgres) List(ctx context.Context, f ListFilter) (Page, error) {
	order := `s.received_at DESC, s.id`
	if f.Sort == SortBusBW {
		order = `s.all_reduce_peak_busbw DESC NULLS LAST, ` + order
	}
	// Parameters are cast: Postgres infers a parameter's type from the
	// literal it is first compared with, and the literal 0 is an int, so an
	// uncast $4 overflowed at 2 GiB of memory.
	const where = `s.status = 'listed'
			AND ($1::text = '' OR s.sku = $1::text)
			AND ($2::int = 0 OR s.nodes = $2::int)
			AND ($3::text = '' OR s.cpu_model = $3::text)
			AND ($4::bigint = 0 OR s.memory_bytes >= $4::bigint)`
	args := []any{f.SKU, f.Nodes, f.CPU, f.MinMemoryBytes}
	rows, err := p.pool.Query(ctx, `SELECT `+summaryCols+` FROM submissions s WHERE `+where+`
		ORDER BY `+order+` LIMIT $5`, append(args, f.Limit)...)
	if err != nil {
		return Page{}, err
	}
	var pg Page
	pg.Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Summary, error) {
		var s Summary
		return s, row.Scan(summaryDest(&s)...)
	})
	if err != nil {
		return Page{}, err
	}
	// Count no further than one past MaxPageTotal (see Page).
	var n int
	if err := p.pool.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM submissions s WHERE `+where+`
		LIMIT $5) c`, append(args, MaxPageTotal+1)...).Scan(&n); err != nil {
		return Page{}, err
	}
	pg.Total, pg.More = min(n, MaxPageTotal), n > MaxPageTotal
	return pg, nil
}

// CPUs implements Public.
func (p *Postgres) CPUs(ctx context.Context) ([]string, error) {
	rows, err := p.pool.Query(ctx, `SELECT cpu_model FROM submissions
		WHERE status = 'listed' AND cpu_model <> ''
		GROUP BY cpu_model ORDER BY count(*) DESC, cpu_model`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// SKUs implements Public.
func (p *Postgres) SKUs(ctx context.Context) ([]SKUCount, error) {
	rows, err := p.pool.Query(ctx, `SELECT sku, count(*) FROM submissions
		WHERE status = 'listed' GROUP BY sku ORDER BY count(*) DESC, sku`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (SKUCount, error) {
		var c SKUCount
		return c, row.Scan(&c.SKU, &c.Count)
	})
}

// Rank implements Public.
func (p *Postgres) Rank(ctx context.Context, sku string, gpusPerNode, nodes int, busbw float64, excludeID string) (int, int, error) {
	var le, total int
	err := p.pool.QueryRow(ctx, `SELECT
			count(*) FILTER (WHERE all_reduce_peak_busbw <= $4::double precision),
			count(*)
		FROM submissions
		WHERE status = 'listed' AND sku = $1::text AND gpus_per_node = $2::int AND nodes = $3::int
			AND id <> $5::text AND all_reduce_peak_busbw IS NOT NULL`,
		sku, gpusPerNode, nodes, busbw, excludeID).Scan(&le, &total)
	if err != nil {
		return 0, 0, fmt.Errorf("rank: %w", err)
	}
	return le, total, nil
}

// DeleteByOwner implements Public.
func (p *Postgres) DeleteByOwner(ctx context.Context, id, tokenHash string) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		var stored string
		err := tx.QueryRow(ctx, `SELECT manage_token_hash FROM submission_private WHERE id = $1 FOR UPDATE`,
			id).Scan(&stored)
		if errors.Is(err, pgx.ErrNoRows) {
			return p.notFoundOrGone(ctx, id)
		}
		if err != nil {
			return err
		}
		if stored != tokenHash {
			return ErrForbidden
		}
		return deleteTx(ctx, tx, id, ActorOwner, "deleted by submitter")
	})
}

// deleteTx removes a submission (private row cascades) and leaves a
// tombstone.
func deleteTx(ctx context.Context, tx pgx.Tx, id, actor, reason string) error {
	var digest string
	err := tx.QueryRow(ctx, `DELETE FROM submissions WHERE id = $1 RETURNING payload_digest`, id).Scan(&digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO tombstones (id, actor, reason, payload_digest) VALUES ($1, $2, $3, $4)`,
		id, actor, reason, digest)
	return err
}

// adminCols must match adminDest.
const adminCols = summaryCols + `, s.payload_digest,
	coalesce(p.check_failures, '[]'), coalesce(p.private_digests, '{}'), s.notes, s.rules_version`

type adminScan struct {
	rec                      AdminRecord
	failures, digests, notes []byte
}

func (a *adminScan) dest() []any {
	return append(summaryDest(&a.rec.Summary), &a.rec.PayloadDigest, &a.failures, &a.digests,
		&a.notes, &a.rec.RulesVersion)
}

func (a *adminScan) finish() (AdminRecord, error) {
	if err := json.Unmarshal(a.notes, &a.rec.Notes); err != nil {
		return a.rec, err
	}
	if err := json.Unmarshal(a.failures, &a.rec.Private.CheckFailures); err != nil {
		return a.rec, err
	}
	if err := json.Unmarshal(a.digests, &a.rec.Private.PrivateDigests); err != nil {
		return a.rec, err
	}
	return a.rec, nil
}

// AdminList implements Admin.
func (p *Postgres) AdminList(ctx context.Context, status string, limit int) ([]AdminRecord, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+adminCols+` FROM submissions s
		LEFT JOIN submission_private p ON p.id = s.id
		WHERE ($1 = '' OR s.status = $1)
		ORDER BY s.received_at DESC, s.id LIMIT $2`, status, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (AdminRecord, error) {
		var a adminScan
		if err := row.Scan(a.dest()...); err != nil {
			return a.rec, err
		}
		return a.finish()
	})
}

// AdminGet implements Admin.
func (p *Postgres) AdminGet(ctx context.Context, id string) (*AdminRecord, error) {
	var a adminScan
	var payload []byte
	err := p.pool.QueryRow(ctx, `SELECT `+adminCols+`, s.payload FROM submissions s
		LEFT JOIN submission_private p ON p.id = s.id WHERE s.id = $1`, id).Scan(append(a.dest(), &payload)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rec, err := a.finish()
	rec.Payload = payload
	return &rec, err
}

// SetStatus implements Admin.
func (p *Postgres) SetStatus(ctx context.Context, id, status, actor, reason string) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE submissions SET status = $2 WHERE id = $1`, id, status)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return logAction(ctx, tx, actor, "status:"+status, id, reason)
	})
}

// AdminDelete implements Admin.
func (p *Postgres) AdminDelete(ctx context.Context, id, actor, reason string) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		if err := deleteTx(ctx, tx, id, actor, reason); err != nil {
			return err
		}
		return logAction(ctx, tx, actor, "delete", id, reason)
	})
}

// operatorActed is true for submissions an operator has acted on.
const operatorActed = `EXISTS (SELECT 1 FROM admin_actions a WHERE a.submission_id = s.id AND a.actor <> '` + ActorRules + `')`

// Stale implements Classifier.
func (p *Postgres) Stale(ctx context.Context, version int, afterID string, limit int) ([]Stored, error) {
	rows, err := p.pool.Query(ctx, `SELECT s.id, s.payload FROM submissions s
		WHERE s.rules_version < $1 AND s.id > $2 AND NOT `+operatorActed+`
		ORDER BY s.id LIMIT $3`, version, afterID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Stored, error) {
		var st Stored
		err := row.Scan(&st.ID, &st.Payload)
		return st, err
	})
}

// Reclassify implements Classifier.
func (p *Postgres) Reclassify(ctx context.Context, id string, c Classification) (before string, updated bool, err error) {
	notes, err := json.Marshal(nonNil(c.Notes))
	if err != nil {
		return "", false, err
	}
	failures, err := json.Marshal(nonNil(c.CheckFailures))
	if err != nil {
		return "", false, err
	}
	err = pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		// The row lock serializes this with SetStatus, so an operator's
		// decision made meanwhile is never overwritten.
		err := tx.QueryRow(ctx, `SELECT s.status FROM submissions s
			WHERE s.id = $1 AND s.rules_version < $2 AND NOT `+operatorActed+`
			FOR UPDATE`, id, c.RulesVersion).Scan(&before)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE submissions SET status = $2, sku = $3, gpus_per_node = $4,
			nodes = $5, all_reduce_peak_busbw = $6, notes = $7, rules_version = $8 WHERE id = $1`,
			id, c.Status, c.SKU, c.GPUsPerNode, c.Nodes, nullFloat(c.AllReducePeakBusBW),
			string(notes), c.RulesVersion); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE submission_private SET check_failures = $2 WHERE id = $1`,
			id, string(failures)); err != nil {
			return err
		}
		updated = true
		if before == c.Status {
			return nil
		}
		return logAction(ctx, tx, ActorRules, "status:"+c.Status, id, "reclassified by rules v"+strconv.Itoa(c.RulesVersion)+" from "+before)
	})
	return before, updated, err
}

func logAction(ctx context.Context, tx pgx.Tx, actor, action, id, reason string) error {
	_, err := tx.Exec(ctx, `INSERT INTO admin_actions (actor, action, submission_id, reason)
		VALUES ($1, $2, $3, $4)`, actor, action, id, reason)
	return err
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullInt(n int64) any {
	if n == 0 {
		return nil
	}
	return n
}

func nullFloat(f float64) any {
	if f == 0 {
		return nil
	}
	return f
}
