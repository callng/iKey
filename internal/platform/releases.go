package platform

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/mod/semver"
)

type ReleaseInfo struct {
	Version string `json:"version"`
	Force   bool   `json:"force_update"`
	URL     string `json:"update_url"`
	Notes   string `json:"release_notes"`
}

func version(v string) string { return "v" + strings.TrimPrefix(v, "v") }

func (info ReleaseInfo) newerThan(client string) bool {
	return info.Version != "" && semver.Compare(version(client), version(info.Version)) < 0
}

func (info ReleaseInfo) valid() bool {
	if len(info.Version) >= 80 || !semver.IsValid(version(info.Version)) || len(info.Notes) > 32000 {
		return false
	}
	if info.URL == "" {
		return true
	}
	u, err := url.Parse(info.URL)
	return err == nil && len(info.URL) <= 4096 && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}

type releaseInput struct {
	ReleaseInfo
	DraftID    int64  `json:"draft_id"`
	Revision   int64  `json:"revision"`
	CurrentID  *int64 `json:"current_id"`
	RollbackID int64  `json:"rollback_id"`
}

func (in *releaseInput) normalize() {
	in.Version = strings.TrimPrefix(strings.TrimSpace(in.Version), "v")
	in.URL = strings.TrimSpace(in.URL)
	in.Notes = strings.TrimSpace(in.Notes)
}

func releaseHistory(r *request) (any, error) {
	return r.rows(`SELECT h.id,h.version,h.force_update,h.update_url,h.release_notes,h.revision,
        h.updated_at,h.published_at,coalesce(o.username,'历史配置') AS author,
        CASE WHEN h.published_at IS NULL THEN 'draft'
             WHEN h.id=a.current_release_id THEN 'current' ELSE 'history' END AS status
        FROM app_releases h JOIN apps a ON h.app_id=a.id
        LEFT JOIN operators o ON o.id=h.author_id
        WHERE h.app_id=$1 ORDER BY (h.id=a.current_release_id) DESC NULLS LAST,
        h.updated_at DESC,h.id DESC`, r.target())
}

func releaseID(r *request) (int64, error) {
	id, err := strconv.ParseInt(r.web.Param("release_id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, invalid("版本记录编号有误")
	}
	return id, nil
}

func (r *request) storeRelease(app int64, in releaseInput, publish bool) (int64, error) {
	var published *time.Time
	if publish {
		now := time.Now().UTC()
		published = &now
	}
	var id int64
	if in.DraftID == 0 {
		err := r.tx.QueryRow(r, `INSERT INTO app_releases
            (app_id,version,force_update,update_url,release_notes,author_id,published_at)
            VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id`, app, in.Version, in.Force, in.URL, in.Notes, r.actor.ID, published).Scan(&id)
		return id, err
	}
	err := r.tx.QueryRow(r, `UPDATE app_releases SET version=$2,force_update=$3,update_url=$4,
        release_notes=$5,author_id=$6,published_at=$7,revision=revision+1,updated_at=clock_timestamp()
        WHERE app_id=$1 AND id=$8 AND published_at IS NULL AND revision=$9 RETURNING id`,
		app, in.Version, in.Force, in.URL, in.Notes, r.actor.ID, published, in.DraftID, in.Revision).Scan(&id)
	if err == nil {
		return id, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, conflict("DRAFT_CHANGED", "草稿已经变更或发布，请刷新版本历史")
	}
	return 0, err
}

func saveDraft(r *request) (any, error) {
	var in releaseInput
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	in.normalize()
	if !in.ReleaseInfo.valid() {
		return nil, invalid("请检查版本号、下载地址和更新说明")
	}
	in.DraftID = 0
	if r.web.Request.Method == "PUT" {
		id, err := releaseID(r)
		if err != nil {
			return nil, err
		}
		in.DraftID = id
	}
	app := r.target()
	return r.opOnce(fmt.Sprintf("release.draft:%d", app), in, func() (any, error) {
		id, err := r.storeRelease(app, in, false)
		if err != nil {
			return nil, err
		}
		return object{"id": id}, r.log("release.draft", id, app, 0, in.Version)
	})
}

func (r *request) releaseCandidate(app int64, in *releaseInput, current int64, previous ReleaseInfo) error {
	if in.CurrentID != nil && *in.CurrentID != current {
		return conflict("RELEASE_CHANGED", "当前版本已变更，请重新预览")
	}
	if in.RollbackID > 0 {
		if in.RollbackID == current {
			return conflict("RELEASE_CURRENT", "该版本已经生效")
		}
		return r.tx.QueryRow(r, `SELECT version,force_update,update_url,release_notes FROM app_releases
            WHERE app_id=$1 AND id=$2 AND published_at IS NOT NULL`, app, in.RollbackID).
			Scan(&in.Version, &in.Force, &in.URL, &in.Notes)
	}
	if !in.ReleaseInfo.valid() || in.URL == "" || in.Notes == "" {
		return invalid("请填写有效的版本号、完整的 HTTP(S) 下载地址和更新说明")
	}
	if in.DraftID != 0 {
		var latest bool
		err := r.tx.QueryRow(r, `SELECT EXISTS(SELECT FROM app_releases
			WHERE app_id=$1 AND id=$2 AND published_at IS NULL AND revision=$3)`,
			app, in.DraftID, in.Revision).Scan(&latest)
		if err != nil {
			return err
		}
		if !latest {
			return conflict("DRAFT_CHANGED", "草稿已经变更或发布，请刷新版本历史")
		}
	}
	if previous.Version != "" && !in.newerThan(previous.Version) {
		return conflict("VERSION_NOT_NEWER", "版本号须高于当前版本，恢复旧版请使用回退")
	}
	var published bool
	err := r.tx.QueryRow(r, `SELECT EXISTS(SELECT FROM app_releases
		WHERE app_id=$1 AND version=$2 AND published_at IS NOT NULL)`, app, in.Version).Scan(&published)
	if err != nil {
		return err
	}
	if published {
		return conflict("VERSION_EXISTS", "此版本已发布过，请从版本历史中恢复")
	}
	return nil
}

// Compare each distinct client version in Go with the same SemVer rules as login.
// A user with several outdated devices is counted only once.
func (r *request) releaseImpact(app int64, info ReleaseInfo) (int64, error) {
	rows, err := r.tx.Query(r, `SELECT DISTINCT version FROM sessions
        WHERE app_id=$1 AND revoked_at IS NULL AND valid_until>now()`, app)
	if err != nil {
		return 0, err
	}
	var older []string
	for rows.Next() {
		var client string
		if err = rows.Scan(&client); err != nil {
			rows.Close()
			return 0, err
		}
		if info.newerThan(client) {
			older = append(older, client)
		}
	}
	if err = rows.Err(); err != nil {
		return 0, err
	}
	if len(older) == 0 {
		return 0, nil
	}
	var users int64
	err = r.tx.QueryRow(r, `SELECT count(DISTINCT subject_id) FROM sessions WHERE app_id=$1
        AND revoked_at IS NULL AND valid_until>now() AND version=ANY($2)`, app, older).Scan(&users)
	return users, err
}

func previewRelease(r *request) (any, error) {
	var in releaseInput
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	in.normalize()
	var current int64
	var policy Policy
	app := r.target()
	err := r.tx.QueryRow(r, "SELECT coalesce(current_release_id,0),policy FROM apps WHERE id=$1 FOR SHARE", app).Scan(&current, &policy)
	if err != nil {
		return nil, err
	}
	if err = r.releaseCandidate(app, &in, current, policy.ReleaseInfo); err != nil {
		return nil, err
	}
	count, err := r.releaseImpact(app, in.ReleaseInfo)
	if err != nil {
		return nil, err
	}
	return object{"release": in.ReleaseInfo, "current_id": current, "current_version": policy.Version, "affected_users": count}, nil
}

// Keep the public v1 policy projection in the same transaction as its immutable
// source record. A settings update always copies this part from the locked row.
func (r *request) activateRelease(app, id int64, info ReleaseInfo) error {
	_, err := r.tx.Exec(r, `UPDATE apps SET current_release_id=$2,release_changed_at=clock_timestamp(),
        policy=policy || $3::jsonb WHERE id=$1`, app, id, info)
	return err
}

func publishRelease(r *request) (any, error) {
	var in releaseInput
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	in.normalize()
	app := r.target()
	action := "release.publish"
	in.RollbackID = 0
	if r.web.Param("release_id") != "" {
		id, err := releaseID(r)
		if err != nil {
			return nil, err
		}
		in.RollbackID = id
		action = "release.rollback"
	}
	return r.opOnce(fmt.Sprintf("%s:%d", action, app), in, func() (any, error) {
		var current int64
		var policy Policy
		err := r.tx.QueryRow(r, "SELECT coalesce(current_release_id,0),policy FROM apps WHERE id=$1 FOR UPDATE", app).Scan(&current, &policy)
		if err != nil {
			return nil, err
		}
		if err = r.releaseCandidate(app, &in, current, policy.ReleaseInfo); err != nil {
			return nil, err
		}
		id := in.RollbackID
		if id == 0 {
			id, err = r.storeRelease(app, in, true)
			if err != nil {
				return nil, err
			}
		}
		if err = r.activateRelease(app, id, in.ReleaseInfo); err != nil {
			return nil, err
		}
		return object{"id": id}, r.log(action, id, app, 0, policy.Version+" → "+in.Version)
	})
}
