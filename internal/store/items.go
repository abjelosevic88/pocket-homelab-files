package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// ---------- item ids ----------

// An item id is a short number for one file or folder of one person, so it
// can have an address another Pocket app keeps (pocket://files/file/12).

// Item is where an item id points.
type Item struct {
	ID    int64
	Space string
	Path  string
	IsDir bool
}

// ItemIDs gives the ids of these paths in one place, making the missing
// ones; the answer is keyed by path.
func (s *Store) ItemIDs(ctx context.Context, uid int64, space string, paths []string, isDir []bool) (map[string]int64, error) {
	out := map[string]int64{}
	if len(paths) == 0 {
		return out, nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for i, p := range paths {
		var id int64
		err := tx.QueryRowContext(ctx, `INSERT INTO item_ids (user_id, space, path, is_dir) VALUES (?, ?, ?, ?)
			ON CONFLICT(user_id, space, path) DO UPDATE SET is_dir = excluded.is_dir RETURNING id`, uid, space, p, boolInt(isDir[i])).Scan(&id)
		if err != nil {
			return nil, err
		}
		out[p] = id
	}
	return out, tx.Commit()
}

// ItemID looks up the id of a path without making one (0 = none yet).
func (s *Store) ItemID(ctx context.Context, uid int64, space, path string) int64 {
	var id int64
	_ = s.DB.QueryRowContext(ctx, `SELECT id FROM item_ids WHERE user_id = ? AND space = ? AND path = ?`, uid, space, path).Scan(&id)
	return id
}

// ItemByID is where one of the person's item ids points; ErrNotFound when
// it is not theirs.
func (s *Store) ItemByID(ctx context.Context, uid, id int64) (*Item, error) {
	it := &Item{ID: id}
	var d int
	err := s.DB.QueryRowContext(ctx, `SELECT space, path, is_dir FROM item_ids WHERE id = ? AND user_id = ?`, id, uid).Scan(&it.Space, &it.Path, &d)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	it.IsDir = d == 1
	return it, nil
}

// MoveItemIDs follows a rename or move: the ids under from (in fromSpace)
// now point under to (in toSpace). A home is one person's (its owner), any
// other place is the same for everyone who may open it; so a move out of or
// into a home takes along only that person's ids.
func (s *Store) MoveItemIDs(ctx context.Context, fromSpace string, fromOwner int64, from, toSpace string, toOwner int64, to string) {
	q := `UPDATE OR IGNORE item_ids SET space = ?, path = ? || substr(path, ?) WHERE space = ? AND (path = ? OR path LIKE ? ESCAPE '\')`
	args := []any{toSpace, to, len(from) + 1, fromSpace, from, likeEscape(strings.TrimSuffix(from, "/")) + "/%"}
	switch {
	case fromSpace == "home":
		q += ` AND user_id = ?`
		args = append(args, fromOwner)
	case toSpace == "home":
		q += ` AND user_id = ?`
		args = append(args, toOwner)
	}
	_, _ = s.DB.ExecContext(ctx, q, args...)
}

// ItemIDsIn are the ids a person already has in one place, by path (one
// query, for listing a whole home).
func (s *Store) ItemIDsIn(ctx context.Context, uid int64, space string) (map[string]int64, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT path, id FROM item_ids WHERE user_id = ? AND space = ?`, uid, space)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var p string
		var id int64
		if err := rows.Scan(&p, &id); err != nil {
			return nil, err
		}
		out[p] = id
	}
	return out, rows.Err()
}
