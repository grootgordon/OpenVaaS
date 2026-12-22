package vod

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/db"
	"github.com/grootgordon/OpenVaaS/pkg/idgen"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// Concurrent PUTs stream to different objects. Only a successful conditional
// transaction publishes the part number, and refresh keeps published parts.
type uploadPart struct {
	id, key string
	number  int
}

func (s *Store) stagePart(ctx context.Context, u *UploadSession, number int) (*uploadPart, error) {
	id := idgen.Hex(16)
	p := &uploadPart{id: id, key: partKey(u.ObjectKey, number) + "." + id, number: number}
	_, err := s.db.ExecContext(ctx, `INSERT INTO vod_upload_parts(part_id,tenant_id,upload_id,part_no,object_key,size_bytes,status,created_at)
        VALUES(?,?,?,?,?,0,'Staged',?)`, id, u.TenantID, u.ID, number, p.key, db.Now())
	return p, err
}

func (s *Store) publishPart(ctx context.Context, u *UploadSession, p *uploadPart, size, limit int64, digest string) error {
	if size <= 0 {
		return openapi.InvalidParameter("upload part is empty")
	}
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		// Serialize only the short metadata update with refresh and completion.
		// Increment even within one millisecond so MySQL reports a changed row.
		now := db.Now()
		if err := checkUploadChange(tx.ExecContext(ctx, `UPDATE vod_upload_sessions SET updated_at=CASE WHEN updated_at>=? THEN updated_at+1 ELSE ? END
            WHERE tenant_id=? AND id=? AND status='Pending' AND token_hash=? AND expires_at>?`, now, now, u.TenantID, u.ID, u.TokenHash, now)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE vod_upload_parts SET status='Retired' WHERE tenant_id=? AND upload_id=? AND part_no=? AND status='Ready'`, u.TenantID, u.ID, p.number); err != nil {
			return err
		}
		var used int64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(size_bytes),0) FROM vod_upload_parts WHERE tenant_id=? AND upload_id=? AND status='Ready'`, u.TenantID, u.ID).Scan(&used); err != nil {
			return err
		}
		if size > limit-used {
			return openapi.NewError("EntityTooLarge", 413, "combined upload exceeds the maximum size")
		}
		return checkUploadChange(tx.ExecContext(ctx, `UPDATE vod_upload_parts SET status='Ready',size_bytes=?,sha256_hex=? WHERE tenant_id=? AND upload_id=? AND part_id=? AND status='Staged'`, size, digest, u.TenantID, u.ID, p.id))
	})
}

// If a COMMIT acknowledgement was lost, an already published part must win.
func (s *Store) abandonPart(ctx context.Context, u *UploadSession, p *uploadPart) error {
	_, err := s.db.ExecContext(ctx, `UPDATE vod_upload_parts SET status='Retired' WHERE tenant_id=? AND upload_id=? AND part_id=? AND status='Staged'`, u.TenantID, u.ID, p.id)
	return err
}

func (s *Store) uploadedParts(ctx context.Context, u *UploadSession) ([]UploadedPart, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT part_no,size_bytes,sha256_hex FROM vod_upload_parts WHERE tenant_id=? AND upload_id=? AND status='Ready' ORDER BY part_no`, u.TenantID, u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var parts []UploadedPart
	for rows.Next() {
		var p UploadedPart
		if err := rows.Scan(&p.PartNumber, &p.Size, &p.SHA256); err != nil {
			return nil, err
		}
		parts = append(parts, p)
	}
	return parts, rows.Err()
}

func (s *Store) readyParts(ctx context.Context, u *UploadSession, total int) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT part_no,object_key FROM vod_upload_parts WHERE tenant_id=? AND upload_id=? AND status='Ready' AND part_no<=?`, u.TenantID, u.ID, total)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := make([]string, total)
	for rows.Next() {
		var number int
		var key string
		if err := rows.Scan(&number, &key); err != nil {
			return nil, err
		}
		if number > 0 && number <= total {
			keys[number-1] = key
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// An upload in progress during an upgrade may still have legacy parts.
	for i, key := range keys {
		if key == "" {
			keys[i] = partKey(u.ObjectKey, i+1)
		}
	}
	return keys, nil
}

// Run outside the upload transaction. Object deletion is idempotent and a
// failed delete leaves a durable row for another pass, including after restart.
func (s *Service) collectUploadParts(ctx context.Context) error {
	cutoff := time.Now().Add(-24 * time.Hour).UnixMilli()
	if _, err := s.store.db.ExecContext(ctx, `UPDATE vod_upload_parts SET status='Retired'
        WHERE (status='Staged' AND created_at<?) OR
        (status='Ready' AND EXISTS (SELECT 1 FROM vod_upload_sessions u WHERE u.id=vod_upload_parts.upload_id AND u.tenant_id=vod_upload_parts.tenant_id AND u.expires_at<? AND u.status='Pending'))`, cutoff, cutoff); err != nil {
		return err
	}
	return s.collectRetiredParts(ctx, nil)
}

// Completion tries to reclaim its own objects immediately. The periodic
// collector has a bounded batch and retries any work left by a failed request.
func (s *Service) collectRetiredParts(ctx context.Context, u *UploadSession) error {
	query := `SELECT p.part_id,p.object_key,t.store,t.bucket
        FROM vod_upload_parts p JOIN vod_tenant_settings t ON t.tenant_id=p.tenant_id
        WHERE p.status='Retired'`
	var args []any
	if u != nil {
		query += " AND p.tenant_id=? AND p.upload_id=?"
		args = []any{u.TenantID, u.ID}
	} else {
		query += " ORDER BY p.created_at LIMIT 500"
	}
	rows, err := s.store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	type target struct{ id, key, store, bucket string }
	var targets []target
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.id, &t.key, &t.store, &t.bucket); err != nil {
			rows.Close()
			return err
		}
		targets = append(targets, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var first error
	var removed []any
	flush := func() error {
		if len(removed) == 0 {
			return nil
		}
		marks := strings.TrimSuffix(strings.Repeat("?,", len(removed)), ",")
		_, err := s.store.db.ExecContext(ctx, "DELETE FROM vod_upload_parts WHERE status='Retired' AND part_id IN ("+marks+")", removed...)
		removed = removed[:0]
		return err
	}
	for _, t := range targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		st, err := s.stores.Get(t.store)
		if err == nil {
			err = st.Delete(ctx, t.bucket, t.key)
		}
		if err == nil || errors.Is(err, storage.ErrNotFound) {
			removed = append(removed, t.id)
			if len(removed) == 250 {
				if err := flush(); err != nil {
					return err
				}
			}
		} else if first == nil {
			first = err
		}
	}
	if err := flush(); err != nil {
		return err
	}
	return first
}
