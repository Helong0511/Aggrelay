package resload

import (
	"context"
	"database/sql"
	"encoding/json"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
)

// Store 持久化资源调度决策记录，并限制内存中的历史样本条数。
type Store struct {
	db  *sql.DB
	mu  sync.Mutex
	mem []Record
}

// NewStore 构造资源调度记录存储。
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
	// 决策记录写库失败不阻断调度（内存记录已更新），但必须告警，避免监控盲区。
	if _, err := s.db.ExecContext(ctx, `
INSERT INTO resource_schedule_logs
    (id, profile, direction, reason, trigger_snapshot, before_alloc, after_alloc, applied, effect, rolled_back, created_at)
VALUES ($1::uuid, $2, $3, $4, $5::jsonb, $6::jsonb, $7::jsonb, $8::jsonb, $9::jsonb, $10, $11)`,
		rec.ID, rec.Profile, rec.Direction, rec.Reason, string(trigger), string(before), string(after), string(applied), string(effect), rec.RolledBack, rec.CreatedAt); err != nil {
		logx.WithContext(ctx).Errorf("写入资源调度决策日志失败: %v", err)
	}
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
	// 效果回写失败不回滚已生效的资源配额，但需记录错误供对账。
	if _, err := s.db.ExecContext(ctx, `
UPDATE resource_schedule_logs
SET effect = $2::jsonb, rolled_back = $3, after_alloc = $4::jsonb
WHERE id = $1::uuid`, id, string(payload), rolledBack, string(afterJSON)); err != nil {
		logx.WithContext(ctx).Errorf("回写资源调度执行效果失败: %v", err)
	}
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
					logx.Errorf("扫描资源调度记录失败，跳过该行: %v", err)
					continue
				}
				decodeRecordJSON := func(label string, raw []byte, dst any) {
					if len(raw) == 0 {
						return
					}
					if err := json.Unmarshal(raw, dst); err != nil {
						logx.Errorf("解析资源调度记录 %s 的 %s 失败: %v", rec.ID, label, err)
					}
				}
				decodeRecordJSON("trigger", trigger, &rec.Trigger)
				decodeRecordJSON("before", before, &rec.Before)
				decodeRecordJSON("after", after, &rec.After)
				decodeRecordJSON("applied", applied, &rec.Applied)
				decodeRecordJSON("effect", effect, &rec.Effect)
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
	countBacklog := func(label, query string) int64 {
		var n int64
		if err := s.db.QueryRowContext(ctx, query).Scan(&n); err != nil {
			logx.Errorf("查询%s积压量失败，按 0 降级: %v", label, err)
		}
		return n
	}
	outbox = countBacklog("事件队列", `SELECT count(*) FROM sys_event_outbox WHERE event_status IN ('pending', 'failed')`)
	tasks = countBacklog("任务队列", `SELECT count(*) FROM tasks WHERE status IN ('pending', 'submitted')`)
	uploads = countBacklog("上传会话", `SELECT count(*) FROM upload_sessions WHERE status IN ('uploading', 'merging')`)
	sched = countBacklog("定时任务", `SELECT count(*) FROM scheduler_job_runs WHERE status = 'running'`)
	return
}
