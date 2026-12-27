package platform

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"ikey/internal/store"
)

type jobSpec struct {
	Resource string            `json:"resource"`
	Action   string            `json:"action"`
	IDs      []int64           `json:"ids"`
	Exclude  []int64           `json:"exclude"`
	Filters  map[string]string `json:"filters"`
	All      bool              `json:"all"`
	Expected *int64            `json:"expected"`
}

func validJob(job jobSpec, a operator) bool {
	if job.Action == "export" {
		return slices.Contains([]string{"cards", "users", "ledger", "batches", "audit", "redemptions", "agents"}, job.Resource)
	}
	if job.Resource == "users" {
		return a.can("users") && a.userAction(job.Action) && slices.Contains([]string{"freeze", "unfreeze", "kick", "unbind"}, job.Action)
	}
	return job.Resource == "cards" && job.Action == "void" && a.can("cards")
}

func createJob(r *request) (any, error) {
	var in jobSpec
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	if !validJob(in, r.actor) || !in.All && len(in.IDs) == 0 {
		return nil, invalid("请选择任务和处理目标")
	}
	return r.opOnce("job", in, func() (any, error) {
		values := url.Values{}
		if in.All {
			for key, value := range in.Filters {
				values.Set(key, value)
			}
		}
		q, err := r.selectRows(in.Resource, values)
		if err != nil {
			return nil, err
		}
		if !in.All {
			q.filter(q.id + "=ANY(" + q.param(in.IDs) + ")")
		}
		if len(in.Exclude) > 0 {
			q.filter(q.id + "<>ALL(" + q.param(in.Exclude) + ")")
		}
		var id int64
		if err = r.tx.QueryRow(r, "INSERT INTO jobs(operator_id,resource,action,total) VALUES($1,$2,$3,0) RETURNING id", r.actor.ID, in.Resource, in.Action).Scan(&id); err != nil {
			return nil, err
		}
		query := "INSERT INTO job_items(job_id,target_id) SELECT " + q.param(id) + "," + q.id + q.source()
		tag, err := r.tx.Exec(r, query, q.args...)
		if err != nil {
			return nil, err
		}
		n := tag.RowsAffected()
		if in.Expected != nil && n != *in.Expected {
			return nil, conflict("SELECTION_CHANGED", "目标数量已变化，请刷新列表再确认")
		}
		if n == 0 {
			return nil, invalid("没有符合范围的目标")
		}
		if _, err = r.tx.Exec(r, "UPDATE jobs SET total=$1 WHERE id=$2", n, id); err != nil {
			return nil, err
		}
		return object{"id": id, "total": n}, r.log("job.create", id, 0, 0, fmt.Sprintf("%s · %s · %d 条", in.Resource, in.Action, n))
	})
}

func (r *request) updateItems(jobID int64, job jobSpec, ids []int64) (int, error) {
	failed := 0
	reason := "批量任务 " + r.id
	for _, id := range ids {
		err := pgx.BeginFunc(r, r.tx, func(tx pgx.Tx) error {
			step := *r
			step.tx = tx
			step.q = store.New(tx)
			if job.Resource == "cards" {
				_, err := step.voidCard(id, reason, false)
				return err
			}
			return step.applyUser(id, userCommand{Action: job.Action, Reason: reason})
		})
		status, msg := "done", ""
		if err != nil {
			status, msg = "failed", publicError(err).Message
			failed++
		}
		if _, err = r.tx.Exec(r, "UPDATE job_items SET status=$1,error=$2 WHERE job_id=$3 AND target_id=$4", status, msg, jobID, id); err != nil {
			return 0, err
		}
	}
	return failed, nil
}

func (r *request) exportItems(jobID int64, job jobSpec, ids []int64) (int, error) {
	q, err := r.relation(job.Resource)
	if errors.Is(err, forbidden) {
		return r.denyItems(jobID, ids)
	}
	if err != nil {
		return 0, err
	}
	targets := q.param(ids)
	q.filter(q.id + "=ANY(" + targets + ")")
	// Statistics for a just-created job can underestimate its size. Materialize
	// the scoped join once and constrain both sides to the current chunk.
	sql := "WITH visible AS MATERIALIZED (SELECT " + q.columns + q.source() + `), changes AS (
  UPDATE job_items i SET result=to_jsonb(v),
   status=CASE WHEN v.id IS NULL THEN 'failed' ELSE 'done' END,
   error=CASE WHEN v.id IS NULL THEN '目标不可见或已移除' ELSE '' END
  FROM unnest(` + targets + `::bigint[]) AS picked(id) LEFT JOIN visible v ON v.id=picked.id
  WHERE i.job_id=` + q.param(jobID) + ` AND i.target_id=picked.id AND i.target_id=ANY(` + targets + `)
  RETURNING i.status)
  SELECT count(*) FROM changes WHERE status='failed'`
	var failed int
	err = r.tx.QueryRow(r, sql, q.args...).Scan(&failed)
	return failed, err
}

func (r *request) denyItems(jobID int64, ids []int64) (int, error) {
	_, err := r.tx.Exec(r, "UPDATE job_items SET status='failed',error='当前账号无权操作' WHERE job_id=$1 AND target_id=ANY($2)", jobID, ids)
	return len(ids), err
}

// A job row lock leases the next chunk. Commit the business changes and the
// matching progress together, so a process restart can safely resume it.
func (s *Server) runChunk(ctx context.Context) (bool, error) {
	found := false
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var job jobSpec
		var jobID, actorID int64
		err := tx.QueryRow(ctx, `SELECT id,operator_id,action,resource FROM jobs WHERE finished_at IS NULL
   ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&jobID, &actorID, &job.Action, &job.Resource)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		r := &request{Context: ctx, tx: tx, q: store.New(tx), Server: s, id: fmt.Sprint("J", jobID), ip: "worker"}
		authErr := r.loadOperator(actorID)
		if authErr != nil && !errors.Is(authErr, unauthorized) {
			return authErr
		}
		rows, err := tx.Query(ctx, "SELECT target_id FROM job_items WHERE job_id=$1 AND status='pending' ORDER BY target_id LIMIT 50", jobID)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		var failed int
		switch {
		case authErr != nil || !validJob(job, r.actor):
			failed, err = r.denyItems(jobID, ids)
		case job.Action == "export":
			failed, err = r.exportItems(jobID, job, ids)
		default:
			failed, err = r.updateItems(jobID, job, ids)
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE jobs SET done=done+$2,failed=failed+$3,
   finished_at=CASE WHEN done+$2=total THEN clock_timestamp() END WHERE id=$1`, jobID, len(ids), failed)
		return err
	})
	return found, err
}

func (s *Server) maintain(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		for _, statement := range []string{
			"DELETE FROM console_sessions WHERE valid_until<=now()",
			"UPDATE batches SET delivery=NULL WHERE delivery IS NOT NULL AND download_until<=now()",
			"DELETE FROM job_items WHERE job_id IN (SELECT id FROM jobs WHERE finished_at<now()-interval '7 days') AND status='done' AND result IS NOT NULL",
		} {
			if _, err := tx.Exec(ctx, statement); err != nil {
				return err
			}
		}
		var due bool
		if err := tx.QueryRow(ctx, "SELECT NOT EXISTS(SELECT FROM reconciliation WHERE day=current_date)").Scan(&due); err != nil {
			return err
		}
		if due {
			_, err := reconcile(ctx, tx)
			return err
		}
		return nil
	})
}

func (s *Server) Work(ctx context.Context) {
	next := time.Time{}
	for ctx.Err() == nil {
		if time.Now().After(next) {
			if err := s.maintain(ctx); err != nil {
				log.Printf("维护任务: %v", err)
			}
			next = time.Now().Add(time.Minute)
		}
		found, err := s.runChunk(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("处理任务: %v", err)
		}
		if found && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(750 * time.Millisecond):
		}
	}
}

func jobFailures(r *request) (any, error) {
	return r.rows(`SELECT target_id,error FROM job_items i JOIN jobs j ON j.id=i.job_id
  WHERE j.operator_id=$1 AND j.id=$2 AND i.status='failed' ORDER BY target_id LIMIT 200`, r.actor.ID, r.target())
}

func retryJob(r *request) (any, error) {
	var id int64
	err := r.tx.QueryRow(r, `UPDATE jobs SET finished_at=NULL,done=done-failed,failed=0 WHERE id=$1 AND operator_id=$2 AND failed>0
   AND finished_at>now()-interval '7 days' RETURNING id`, r.target(), r.actor.ID).Scan(&id)
	if err != nil {
		return nil, err
	}
	if _, err = r.tx.Exec(r, "UPDATE job_items SET status='pending',error='' WHERE job_id=$1 AND status='failed'", id); err != nil {
		return nil, err
	}
	return nil, r.log("job.retry", id, 0, 0, "重试失败项")
}

func csvValue(value any) string {
	if value == nil {
		return ""
	}
	var text string
	switch v := value.(type) {
	case string:
		text = v
	case json.Number:
		return v.String()
	default:
		raw, _ := json.Marshal(value)
		text = string(raw)
	}
	if strings.HasPrefix(text, "\t") || strings.HasPrefix(text, "\r") || strings.HasPrefix(text, "\n") || strings.ContainsAny(firstNonSpace(text), "=+-@") {
		return "'" + text
	}
	return text
}

func firstNonSpace(text string) string {
	for _, char := range strings.TrimSpace(text) {
		return string(char)
	}
	return ""
}

func jobDownload(r *request) (any, error) {
	var res string
	id := r.target()
	err := r.tx.QueryRow(r, `SELECT resource FROM jobs WHERE operator_id=$1 AND id=$2 AND action='export'
  AND finished_at>now()-interval '7 days'`, r.actor.ID, id).Scan(&res)
	if err != nil {
		return nil, err
	}
	q, err := r.relation(res)
	if err != nil {
		return nil, err
	}
	// Check visibility again at download. A scope reduction also applies to past exports.
	sql := "SELECT item.result FROM job_items item JOIN (SELECT " + q.id + " AS target" + q.source() + ") v ON v.target=item.target_id WHERE job_id=" + q.param(id) + " AND status='done' ORDER BY item.target_id"
	rows, err := r.tx.Query(r, sql, q.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// Spool large exports to a private file. HTTP delivery begins after the
	// complete CSV and its audit event have both succeeded.
	r.export, err = os.CreateTemp("", "ikey-export-*.csv")
	if err != nil {
		return nil, err
	}
	if _, err = r.export.WriteString("\ufeff"); err != nil {
		return nil, err
	}
	writer := csv.NewWriter(r.export)
	writer.UseCRLF = true
	var keys []string
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var row object
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if err := decoder.Decode(&row); err != nil {
			return nil, err
		}
		if keys == nil {
			for k := range row {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			if err := writer.Write(keys); err != nil {
				return nil, err
			}
		}
		values := make([]string, len(keys))
		for i, k := range keys {
			values[i] = csvValue(row[k])
		}
		if err := writer.Write(values); err != nil {
			return nil, err
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if keys == nil {
		return nil, invalid("没有可下载的记录")
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, err
	}
	if _, err = r.export.Seek(0, 0); err != nil {
		return nil, err
	}
	return download{Name: "ikey-" + res + "-" + strconv.FormatInt(id, 10) + ".csv"}, r.log("job.download", id, 0, 0, res)
}
