package hosts

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http"
	"time"
)

type passkey struct {
	ID              string
	Added, LastUsed string
}

func formatTime(unix sql.NullInt64) string {
	if !unix.Valid {
		return "never"
	}
	return time.Unix(unix.Int64, 0).UTC().Format("2 Jan 2006, 15:04 UTC")
}

// settingsPage lists the host's passkeys, with a way to add one and to remove any but the last.
func (h *Hosts) settingsPage(w http.ResponseWriter, r *http.Request) {
	host, _ := h.Current(r)
	rows, err := h.db.QueryContext(r.Context(), `SELECT id, created_at, last_used_at FROM hosts_credentials WHERE host_id = ? ORDER BY created_at, rowid`, host.ID)
	if err != nil {
		h.fail(w, r, "listing passkeys", err)
		return
	}
	defer func() { _ = rows.Close() }()
	var keys []passkey
	for rows.Next() {
		var id []byte
		var added, used sql.NullInt64
		if err := rows.Scan(&id, &added, &used); err != nil {
			h.fail(w, r, "listing passkeys", err)
			return
		}
		keys = append(keys, passkey{ID: base64.RawURLEncoding.EncodeToString(id), Added: formatTime(added), LastUsed: formatTime(used)})
	}
	if err := rows.Err(); err != nil {
		h.fail(w, r, "listing passkeys", err)
		return
	}
	h.render(w, "settings", map[string]any{
		"Title":    "Your passkeys",
		"Host":     host,
		"Passkeys": keys,
	})
}

func (h *Hosts) addBegin(w http.ResponseWriter, r *http.Request) {
	host, _ := h.Current(r)
	u, err := h.userByID(r.Context(), host.ID)
	if err != nil {
		h.fail(w, r, "beginning a registration", err)
		return
	}
	h.beginRegistration(w, r, u, "add", nil)
}

func (h *Hosts) addFinish(w http.ResponseWriter, r *http.Request) {
	host, _ := h.Current(r)
	c, u, cred := h.finishRegistration(w, r, "add")
	if c == nil {
		return
	}
	if u.ID != host.ID {
		h.refuse(w, r, errors.New("the passkey prompt was for another host"))
		return
	}
	if err := addCredential(r.Context(), h.db, u.ID, cred, h.now()); err != nil {
		h.fail(w, r, "adding a passkey", err)
		return
	}
	h.logger.InfoContext(r.Context(), "host added a passkey", "host", u.Name)
	writeJSON(w, map[string]string{"redirect": "/hosts/settings"})
}

// remove deletes one of the host's passkeys, but never their last.
func (h *Hosts) remove(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	host, _ := h.Current(r)
	id, err := base64.RawURLEncoding.DecodeString(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		h.fail(w, r, "removing a passkey", err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	var ids [][]byte
	rows, err := tx.QueryContext(ctx, `SELECT id FROM hosts_credentials WHERE host_id = ?`, host.ID)
	if err != nil {
		h.fail(w, r, "removing a passkey", err)
		return
	}
	for rows.Next() {
		var k []byte
		if err := rows.Scan(&k); err != nil {
			_ = rows.Close()
			h.fail(w, r, "removing a passkey", err)
			return
		}
		ids = append(ids, k)
	}
	_ = rows.Close()
	found := false
	for _, k := range ids {
		found = found || bytes.Equal(k, id)
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	if len(ids) == 1 {
		http.Error(w, "That is your only passkey: add another before removing it.", http.StatusConflict)
		return
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM hosts_credentials WHERE id = ? AND host_id = ?`, id, host.ID); err != nil {
		h.fail(w, r, "removing a passkey", err)
		return
	}
	// The passkey may be on a lost device that is still signed in: sign out all but this one.
	var current []byte
	if c, err := r.Cookie(sessionCookie); err == nil {
		current = hashOf(c.Value)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM hosts_sessions WHERE host_id = ? AND id_hash IS NOT ?`, host.ID, current); err != nil {
		h.fail(w, r, "removing a passkey", err)
		return
	}
	if err := tx.Commit(); err != nil {
		h.fail(w, r, "removing a passkey", err)
		return
	}
	h.logger.InfoContext(ctx, "host removed a passkey", "host", host.Name)
	http.Redirect(w, r, "/hosts/settings", http.StatusSeeOther)
}
