package platform

import (
	"bytes"
	"context"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"ikey/internal/store"
)

type Server struct {
	db     *pgxpool.Pool
	cipher cipher.AEAD
	secure bool
	limit  loginLimiter
}

func New(db *pgxpool.Pool, key string, secure bool) (*Server, error) {
	aead, err := deliveryCipher(key)
	if err != nil {
		return nil, err
	}
	return &Server{db: db, cipher: aead, secure: secure}, nil
}

type object = map[string]any
type request struct {
	context.Context
	*Server
	web    *gin.Context
	tx     pgx.Tx
	q      *store.Queries
	actor  operator
	id     string
	ip     string
	export *os.File
}

type handler func(*request) (any, error)
type fault struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *fault) Error() string        { return e.Message }
func bad(code, msg string) error      { return &fault{400, code, msg} }
func invalid(msg string) error        { return bad("INVALID_ARGUMENT", msg) }
func conflict(code, msg string) error { return &fault{409, code, msg} }
func denied(code, msg string) error   { return &fault{403, code, msg} }

var (
	forbidden    = denied("FORBIDDEN", "当前账号没有此操作权限")
	unauthorized = &fault{401, "LOGIN_REQUIRED", "登录已失效，请重新登录"}
	credentials  = &fault{401, "INVALID_CREDENTIALS", "账号、密码或卡密有误"}
	missing      = &fault{404, "NOT_FOUND", "记录不存在或已移除"}
	limited      = &fault{429, "RATE_LIMIT", "请求过于频繁，请稍后再试"}
)

func publicError(err error) *fault {
	var problem *fault
	if errors.As(err, &problem) {
		return problem
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return missing
	}
	var dbErr *pgconn.PgError
	if errors.As(err, &dbErr) {
		switch dbErr.Code {
		case "23505":
			return &fault{409, "CONFLICT", "记录已存在，请检查名称、编号或操作状态"}
		case "23503", "23514", "22003", "22007", "22P02":
			return &fault{400, "INVALID_RECORD", "数据格式、范围或关联记录有误"}
		case "40P01", "40001":
			return &fault{409, "RETRY", "操作并发冲突，请使用原请求编号重试"}
		}
	}
	return &fault{500, "INTERNAL", "服务暂时不可用，请稍后重试"}
}

type download struct {
	Name  string
	Bytes []byte
}

func (s *Server) endpoint(permission string, fn handler) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 40*time.Second)
		defer cancel()
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
		r := &request{Context: ctx, Server: s, web: c, ip: c.ClientIP(), id: randomCode(10)}
		defer func() {
			if r.export != nil {
				r.export.Close()
				os.Remove(r.export.Name())
			}
		}()
		c.Header("Cache-Control", "no-store")
		c.Header("X-Request-ID", r.id)
		var response any
		err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
			r.tx = tx
			r.q = store.New(tx)
			if permission != "" {
				if err := r.authorize(permission); err != nil {
					return err
				}
			}
			var err error
			response, err = fn(r)
			return err
		})
		if err != nil {
			problem := publicError(err)
			if problem.Status == 500 {
				log.Printf("request %s %s: %v", r.id, c.FullPath(), err)
			}
			if problem.Status != 429 && (r.actor.ID != 0 || c.FullPath() == "/api/console/v1/login" || c.FullPath() == "/api/client/v1/sessions") {
				// Persist the outcome outside the rolled-back business transaction. Only
				// route names and public error codes are logged, never the submitted body.
				_, logErr := s.db.Exec(ctx, `INSERT INTO audit(operator_id,action,target,details,result,ip,request_id)
     VALUES($1,$2,$3,$4,$5,$6,$7)`, optional(r.actor.ID), c.Request.Method+" "+c.FullPath(), c.Param("id"), problem.Message, problem.Code, r.ip, r.id)
				if logErr != nil && ctx.Err() == nil {
					log.Printf("audit %s: %v", r.id, logErr)
				}
			}
			c.JSON(problem.Status, problem)
			return
		}
		if file, ok := response.(download); ok {
			c.Header("Content-Disposition", `attachment; filename="`+file.Name+`"`)
			if r.export != nil {
				c.Header("Content-Type", "text/csv; charset=utf-8")
				http.ServeContent(c.Writer, c.Request, file.Name, time.Time{}, r.export)
			} else {
				c.Data(200, "application/octet-stream", file.Bytes)
			}
			return
		}
		if response == nil {
			response = object{"ok": true}
		}
		c.JSON(200, response)
	}
}

func (r *request) bind(v any) error {
	if r.web.ContentType() != "application/json" {
		return invalid("请求需使用 JSON 格式")
	}
	decoder := json.NewDecoder(r.web.Request.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(v) != nil || decoder.Decode(new(any)) != io.EOF {
		return invalid("请求格式或字段有误")
	}
	return nil
}

func (r *request) target() int64 {
	v, _ := strconv.ParseInt(r.web.Param("id"), 10, 64)
	return v
}

func optional(id int64) *int64 {
	if id == 0 {
		return nil
	}
	return &id
}

func (r *request) log(action string, target any, app, subject int64, details string) error {
	return r.q.AppendAudit(r, store.AppendAuditParams{
		OperatorID: optional(r.actor.ID), AppID: optional(app), SubjectID: optional(subject),
		Action: action, Target: fmt.Sprint(target), Details: details, Ip: r.ip, RequestID: r.id,
	})
}

var keyPattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]{8,100}$`)

// The unique reservation and the business write share the transaction. A competing
// insert waits for commit and then reads its predecessor's result.
func (r *request) once(actor, action string, body any, fn func() (any, error)) (any, error) {
	key := r.web.GetHeader("Idempotency-Key")
	if !keyPattern.MatchString(key) {
		return nil, invalid("请提供 8 到 100 位 Idempotency-Key")
	}
	input, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	hash := digest(string(input))
	tag, err := r.tx.Exec(r, `INSERT INTO requests(actor,action,request_key,fingerprint) VALUES($1,$2,$3,$4)
  ON CONFLICT DO NOTHING`, actor, action, key, hash)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		var previous []byte
		var response json.RawMessage
		err = r.tx.QueryRow(r, "SELECT fingerprint,result FROM requests WHERE actor=$1 AND action=$2 AND request_key=$3", actor, action, key).Scan(&previous, &response)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(previous, hash) {
			return nil, conflict("REQUEST_CONFLICT", "同一个请求编号对应了不同的参数")
		}
		return response, nil
	}
	result, err := fn()
	if err != nil {
		return nil, err
	}
	if result == nil {
		result = object{"ok": true}
	}
	_, err = r.tx.Exec(r, "UPDATE requests SET result=$4 WHERE actor=$1 AND action=$2 AND request_key=$3", actor, action, key, result)
	return result, err
}

func (r *request) opOnce(action string, body any, fn func() (any, error)) (any, error) {
	return r.once("op:"+strconv.FormatInt(r.actor.ID, 10), action, body, fn)
}

func (r *request) one(query string, args ...any) (json.RawMessage, error) {
	var result json.RawMessage
	err := r.tx.QueryRow(r, "SELECT to_jsonb(item) FROM ("+query+") item", args...).Scan(&result)
	return result, err
}

func (r *request) rows(query string, args ...any) ([]json.RawMessage, error) {
	rows, err := r.tx.Query(r, "SELECT to_jsonb(item) FROM ("+query+") item", args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[json.RawMessage])
}

func nonempty(s string, max int) bool { return strings.TrimSpace(s) != "" && len(s) <= max }
