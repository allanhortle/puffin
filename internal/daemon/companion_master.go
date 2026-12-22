package daemon

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/websocket"
)

// Companion has no button that others follow, so puffin makes one: the
// master key's button is copied over every other key whenever it changes,
// and a design tweaked on one key reaches them all. Its expressions read
// their own row and column, so a copy shows its own task.
//
// What a button is comes from Companion's own database, read only, and the
// copy is made the way Companion's interface makes it. Neither is a
// published API, so a Companion upgrade may break this; nothing else of the
// board depends on it.

type location struct {
	PageNumber int `json:"pageNumber"`
	Row        int `json:"row"`
	Column     int `json:"column"`
}

func parseKey(page int, key string) (location, error) {
	r, c, ok := strings.Cut(key, "/")
	row, err1 := strconv.Atoi(r)
	col, err2 := strconv.Atoi(c)
	if !ok || err1 != nil || err2 != nil {
		return location{}, fmt.Errorf("key %q is not row/column", key)
	}
	return location{PageNumber: page, Row: row, Column: col}, nil
}

// propagate copies the master over the other keys when it has changed since
// it was last copied.
func (c *companion) propagate(ctx context.Context) {
	if c.cfg.Master == "" {
		return
	}
	sum, err := c.masterSum(ctx)
	if err != nil {
		if !errors.Is(err, errNoMaster) || c.masterErr == "" {
			c.logMasterErr(err)
		}
		return
	}
	c.masterErr = ""
	if sum == c.masterCopied {
		return
	}
	from, err := parseKey(c.deckPage(), c.cfg.Master)
	if err != nil {
		c.logMasterErr(err)
		return
	}
	var pairs []map[string]location
	for _, key := range c.cfg.Keys {
		if key == c.cfg.Master {
			continue
		}
		to, err := parseKey(c.deckPage(), key)
		if err != nil {
			c.logMasterErr(err)
			return
		}
		pairs = append(pairs, map[string]location{"fromLocation": from, "toLocation": to})
	}
	if err := c.trpc(ctx, "controls.gridBatchTransfer", map[string]any{"operation": "copy", "pairs": pairs}); err != nil {
		c.logMasterErr(fmt.Errorf("copying the master: %w", err))
		return
	}
	c.masterCopied = sum
	slog.Info("companion: copied the master over the other keys", "master", c.cfg.Master, "keys", len(pairs))
}

func (c *companion) deckPage() int {
	if c.cfg.Page == 0 {
		return 1
	}
	return c.cfg.Page
}

func (c *companion) logMasterErr(err error) {
	if err.Error() == c.masterErr {
		return // said once is enough
	}
	c.masterErr = err.Error()
	slog.Warn("companion: "+err.Error(), "master", c.cfg.Master)
}

var errNoMaster = errors.New("no button on the master key")

// masterSum is a hash of the master key's button as Companion has it saved.
func (c *companion) masterSum(ctx context.Context) (string, error) {
	path, err := companionDB()
	if err != nil {
		return "", err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(2000)")
	if err != nil {
		return "", err
	}
	defer db.Close()
	at, err := parseKey(c.deckPage(), c.cfg.Master)
	if err != nil {
		return "", err
	}
	rows, err := db.QueryContext(ctx, `SELECT value FROM pages`)
	if err != nil {
		return "", err
	}
	var id string
	page := 0
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return "", err
		}
		var p struct {
			Controls map[string]map[string]string `json:"controls"`
		}
		if json.Unmarshal([]byte(raw), &p) != nil {
			continue
		}
		page++
		if page == at.PageNumber {
			id = p.Controls[strconv.Itoa(at.Row)][strconv.Itoa(at.Column)]
		}
	}
	rows.Close()
	if id == "" {
		return "", errNoMaster
	}
	var value string
	if err := db.QueryRowContext(ctx, `SELECT value FROM controls WHERE id = ?`, id).Scan(&value); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(value))
	return fmt.Sprintf("%x", sum), nil
}

// companionDB is the newest of Companion's databases: it keeps one in a
// folder for each version it has run as.
func companionDB() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dirs, _ := filepath.Glob(filepath.Join(home, "Library", "Application Support", "companion", "v*", "db.sqlite"))
	if len(dirs) == 0 {
		return "", errors.New("no Companion database found")
	}
	sort.Slice(dirs, func(i, j int) bool { return versionLess(dirs[i], dirs[j]) })
	return dirs[len(dirs)-1], nil
}

// versionLess orders .../v5.1/db.sqlite before .../v5.10/db.sqlite.
func versionLess(a, b string) bool {
	va := strings.Split(strings.TrimPrefix(filepath.Base(filepath.Dir(a)), "v"), ".")
	vb := strings.Split(strings.TrimPrefix(filepath.Base(filepath.Dir(b)), "v"), ".")
	for i := 0; i < len(va) && i < len(vb); i++ {
		x, _ := strconv.Atoi(va[i])
		y, _ := strconv.Atoi(vb[i])
		if x != y {
			return x < y
		}
	}
	return len(va) < len(vb)
}

// trpc makes one call of Companion's interface API, which it serves as tRPC
// over a websocket.
func (c *companion) trpc(ctx context.Context, path string, input any) error {
	base := strings.TrimRight(c.cfg.URL, "/")
	ws, err := websocket.Dial(strings.Replace(base, "http", "ws", 1)+"/trpc", "", base)
	if err != nil {
		return err
	}
	defer ws.Close()
	deadline := time.Now().Add(5 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = ws.SetDeadline(deadline)
	call := map[string]any{"id": 1, "method": "mutation", "params": map[string]any{"path": path, "input": input}}
	if err := websocket.JSON.Send(ws, call); err != nil {
		return err
	}
	for {
		var reply struct {
			ID     int `json:"id"`
			Result *struct {
				Data any `json:"data"`
			} `json:"result"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := websocket.JSON.Receive(ws, &reply); err != nil {
			return err
		}
		if reply.ID != 1 {
			continue
		}
		if reply.Error != nil {
			return errors.New(reply.Error.Message)
		}
		if reply.Result == nil || reply.Result.Data != true {
			return fmt.Errorf("companion answered %v", reply.Result)
		}
		return nil
	}
}
