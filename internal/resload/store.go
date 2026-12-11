package resload

import (
	"context"
	"database/sql"
	"encoding/json"
	"sync"
	"time"

	"github.com/google/uuid"
)

type Store struct {
	db  *sql.DB
	mu  sync.Mutex
	mem []Record
}

func NewStore(db *sql.DB) *Store {
	return &Store{db: db, mem: make([]Record, 0, 64)}
}

func (s *Store) Save(ctx context.Context, rec Record) Record {
	if rec.ID == "" {
		rec.ID = uuid.NewString()
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}
	s.mu.Lock()
	s.mem = append(s.mem, rec)
	if len(s.mem) > 200 {
		s.mem = append([]Record(nil), s.mem[len(s.mem)-200:]...)
	}
	s.mu.Unlock()
	if s.db == nil {
		return rec
	}
	trigger, _ := json.Marshal(rec.Trigger)
	before, _ := json.Marshal(rec.Before)
	after, _ := json.Marshal(rec.After)
	applied, _ := json.Marshal(rec.Applied)
	effect, _ := json.Marshal(rec.Effect)
	_, _ = s.db.ExecContext(ctx, `
INSERT INTO resource_schedule_logs
    (id, profile, direction, reason, trigger_snapshot, before_alloc, after_alloc, applied, effect, rolled_back, created_at)
VALUES ($1::uuid, $2, $3, $4, $5::jsonb, $6::jsonb, $7::jsonb, $8::jsonb, $9::jsonb, $10, $11)`,
		rec.ID, rec.Profile, rec.Direction, rec.Reason, string(trigger), string(before), string(after), string(applied), string(effect), rec.RolledBack, rec.CreatedAt)
	return rec
}

func (s *Store) UpdateEffect(ctx context.Context, id string, effect Effect, rolledBack bool, after Allocation) {
	s.mu.Lock()
	for i := range s.mem {
		if s.mem[i].ID == id {
			s.mem[i].Effect = effect
			s.mem[i].RolledBack = rolledBack
			s.mem[i].After = after
			break
		}
	}
	s.mu.Unlock()
	if s.db == nil || id == "" {
		return
	}
	payload, _ := json.Marshal(effect)
	afterJSON, _ := json.Marshal(after)
	_, _ = s.db.ExecContext(ctx, `
UPDATE resource_schedule_logs
SET effect = $2::jsonb, rolled_back = $3, after_alloc = $4::jsonb
WHERE id = $1::uuid`, id, string(payload), rolledBack, string(afterJSON))
}

func (s *Store) List(ctx context.Context, limit int) []Record {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	if s.db != nil {
		rows, err := s.db.QueryContext(ctx, `
SELECT id::text, profile, direction, reason, trigger_snapshot, before_alloc, after_alloc, applied, effect, rolled_back, created_at
FROM resource_schedule_logs
ORDER BY created_at DESC
LIMIT $1`, limit)
		if err == nil {
			defer rows.Close()
			out := make([]Record, 0, limit)
			for rows.Next() {
				var rec Record
				var trigger, before, after, applied, effect []byte
				if err := rows.Scan(&rec.ID, &rec.Profile, &rec.Direction, &rec.Reason, &trigger, &before, &after, &applied, &effect, &rec.RolledBack, &rec.CreatedAt); err != nil {
					continue
				}
				_ = json.Unmarshal(trigger, &rec.Trigger)
				_ = json.Unmarshal(before, &rec.Before)
				_ = json.Unmarshal(after, &rec.After)
				_ = json.Unmarshal(applied, &rec.Applied)
				_ = json.Unmarshal(effect, &rec.Effect)
				out = append(out, rec)
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.mem)
	if n > limit {
		n = limit
	}
	out := make([]Record, 0, n)
	for i := len(s.mem) - 1; i >= 0 && len(out) < n; i-- {
		out = append(out, s.mem[i])
	}
	return out
}

func (s *Store) QueueBacklog(ctx context.Context) (outbox, tasks, uploads, sched int64) {
	if s == nil || s.db == nil {
		return 0, 0, 0, 0
	}
	_ = s.db.QueryRowContext(ctx, `SELECT count(*) FROM sys_event_outbox WHERE event_status IN ('pending', 'failed')`).Scan(&outbox)
	_ = s.db.QueryRowContext(ctx, `SELECT count(*) FROM tasks WHERE status IN ('pending', 'submitted')`).Scan(&tasks)
	_ = s.db.QueryRowContext(ctx, `SELECT count(*) FROM upload_sessions WHERE status IN ('uploading', 'merging')`).Scan(&uploads)
	_ = s.db.QueryRowContext(ctx, `SELECT count(*) FROM scheduler_job_runs WHERE status = 'running'`).Scan(&sched)
	return
}
