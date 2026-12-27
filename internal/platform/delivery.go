package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MigrateDeliveries needs the deployment key, which isn't part of a SQL migration.
// Commit each batch independently. A restart resumes at the first remaining file.
func MigrateDeliveries(ctx context.Context, db *pgxpool.Pool, key string) error {
	var pending bool
	if err := db.QueryRow(ctx, "SELECT EXISTS(SELECT FROM batches WHERE delivery IS NOT NULL)").Scan(&pending); err != nil || !pending {
		return err
	}
	aead, err := deliveryCipher(key)
	if err != nil {
		return err
	}
	for {
		err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
			var batch int64
			var encrypted []byte
			if err := tx.QueryRow(ctx, `SELECT id,delivery FROM batches WHERE delivery IS NOT NULL
				ORDER BY id LIMIT 1 FOR UPDATE`).Scan(&batch, &encrypted); err != nil {
				return err
			}
			data, err := aead.Open(nil, nil, encrypted, []byte(fmt.Sprint("B", batch)))
			if err != nil {
				return fmt.Errorf("批次 #%d 交付文件解密失败，请检查原 delivery_key", batch)
			}
			codes := bytes.Fields(data)
			hashes := make([][]byte, len(codes))
			sealed := make([][]byte, len(codes))
			for i, code := range codes {
				hashes[i] = digest(string(code))
				sealed[i] = aead.Seal(nil, nil, code, hashes[i])
			}
			// Match on the entire digest, independently of file order and tail collisions.
			_, err = tx.Exec(ctx, `UPDATE cards c SET delivery=f.sealed FROM unnest($2::bytea[],$3::bytea[]) f(hash,sealed)
				WHERE c.batch_id=$1 AND c.status='new' AND c.code_hash=f.hash`, batch, hashes, sealed)
			if err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `UPDATE batches SET delivery=NULL,download_until=NULL WHERE id=$1
				AND NOT EXISTS(SELECT FROM cards WHERE batch_id=$1 AND status='new' AND delivery IS NULL)`, batch)
			if err == nil && tag.RowsAffected() != 1 {
				return fmt.Errorf("批次 #%d 存在未匹配的交付卡密，已保留原文件", batch)
			}
			return err
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

type cardDelivery struct {
	Total   int            `json:"total"`
	Codes   []string       `json:"codes"`
	Skipped map[string]int `json:"skipped"`
}

// Return plaintext only to the current request. Never route a delivery through
// the idempotency result table, an export, or the background job queue.
func (r *request) deliver(in jobSpec) (cardDelivery, error) {
	preview := r.newCardPreview("copy")
	out := cardDelivery{Codes: []string{}, Skipped: preview.Skipped}
	in.Resource = "cards"
	q, err := r.selection(in)
	if err != nil {
		return out, err
	}
	rows, err := r.tx.Query(r, "SELECT "+cardTargetColumns+", c.code_hash,c.delivery"+q.source()+" ORDER BY c.id FOR UPDATE OF c", q.args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var c cardTarget
		var hash, encrypted []byte
		if err := rows.Scan(append(c.fields(), &hash, &encrypted)...); err != nil {
			return out, err
		}
		if !preview.include(c, r.actor, "copy") {
			continue
		}
		code, err := r.cipher.Open(nil, nil, encrypted, hash)
		if err != nil {
			return out, fmt.Errorf("卡密 #%d 解密失败，请检查 delivery_key", c.ID)
		}
		out.Codes = append(out.Codes, string(code))
		ids = append(ids, c.ID)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	out.Total = preview.Total
	if err := preview.verify(in); err != nil {
		return out, err
	}
	if len(ids) > 0 {
		_, err = r.tx.Exec(r, `UPDATE cards SET taken_at=statement_timestamp(),taken_by=$1,revision=revision+1
			WHERE id=ANY($2)`, r.actor.ID, ids)
		if err != nil {
			return out, err
		}
		_, err = r.tx.Exec(r, `INSERT INTO audit(operator_id,app_id,action,target,details,ip,request_id)
			SELECT $1,b.app_id,'card.copy',c.id::text,'提取卡密',$2,$3 FROM cards c
			JOIN batches b ON b.id=c.batch_id WHERE c.id=ANY($4)`, r.actor.ID, r.ip, r.id, ids)
	}
	return out, err
}

func copyCard(r *request) (any, error) {
	return r.deliver(jobSpec{IDs: []int64{r.target()}})
}

func copyCards(r *request) (any, error) {
	var in jobSpec
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	return r.deliver(in)
}

func downloadBatch(r *request) (any, error) {
	id := r.target()
	var issuer, app int64
	err := r.tx.QueryRow(r, "SELECT issuer_id,coalesce(app_id,0) FROM batches WHERE id=$1", id).Scan(&issuer, &app)
	if err != nil {
		return nil, err
	}
	if !r.actor.Admin && (issuer != r.actor.ID || !r.actor.app(app)) {
		return nil, forbidden
	}
	data, err := r.deliver(jobSpec{All: true, Filters: map[string]string{"batch_id": strconv.FormatInt(id, 10)}})
	if err != nil {
		return nil, err
	}
	if len(data.Codes) == 0 {
		return nil, bad("NO_DELIVERY", "本批次没有可交付的卡密，请查看卡密明细")
	}
	file := download{fmt.Sprintf("ikey-batch-%d.txt", id), []byte(strings.Join(data.Codes, "\r\n") + "\r\n")}
	return file, r.log("batch.download", id, app, 0, fmt.Sprintf("下载 %d 张卡密", len(data.Codes)))
}
