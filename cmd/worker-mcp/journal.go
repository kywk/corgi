package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/whippet/corgi/runtime"
)

type workLease struct {
	runtime.Lease
	TaskID               string    `json:"task_id"`
	ProjectID            string    `json:"project_id,omitempty"`
	WorkspaceID          string    `json:"workspace_id,omitempty"`
	UserID               string    `json:"user_id,omitempty"`
	ExpiresAt            time.Time `json:"expires_at"`
	ManifestSHA256       string    `json:"manifest_sha256,omitempty"`
	PolicySnapshotDigest string    `json:"policy_snapshot_digest,omitempty"`
}

func leaseOf(a assignment) workLease {
	l := workLease{Lease: a.Lease, TaskID: a.TaskID, ProjectID: a.ProjectID, WorkspaceID: a.WorkspaceID,
		UserID: a.UserID, ExpiresAt: a.ExpiresAt.UTC()}
	if a.PolicyResources != nil {
		l.ManifestSHA256, l.PolicySnapshotDigest = a.AgentResourceDigests()
	}
	return l
}

type callReceipt struct {
	ToolID string          `json:"tool_id"`
	Digest string          `json:"digest"`
	Stage  string          `json:"stage"`
	Output json.RawMessage `json:"-"`
}

const (
	callPrepared   = "prepared"
	callConsuming  = "consuming"
	callDispatched = "dispatched"
	callComplete   = "complete"
)

type finishRecord struct {
	Status           string `json:"status"`
	Digest           string `json:"digest,omitempty"`
	Output           string `json:"output,omitempty"`
	ResultRef        string `json:"result_ref,omitempty"`
	GatewayVerified  bool   `json:"gateway_verified,omitempty"`
	StoreUnconfirmed bool   `json:"store_unconfirmed,omitempty"`
	Dispatched       bool   `json:"dispatched,omitempty"`
	Rejected         bool   `json:"rejected,omitempty"`
	Rejection        fault  `json:"rejection,omitempty"`
	Confirmed        bool   `json:"confirmed,omitempty"`
}

type journal struct {
	Scope      string     `json:"scope"`
	ClaimID    string     `json:"claim_id,omitempty"`
	Empty      bool       `json:"empty,omitempty"`
	Lease      *workLease `json:"lease,omitempty"`
	Offered    bool       `json:"offered,omitempty"`
	StopReason string     `json:"stop_reason,omitempty"`
	// Stopped records that the daemon confirmed the host process group is gone.
	// Only then may an unanswered tool call or an unacknowledged offer be closed.
	Stopped bool                   `json:"stopped,omitempty"`
	Calls   map[string]callReceipt `json:"calls,omitempty"`
	Finish  *finishRecord          `json:"finish,omitempty"`
}

func (j journal) toolUnconfirmed() bool {
	if j.Stopped {
		return false
	}
	for _, call := range j.Calls {
		if call.Stage == callDispatched {
			return true
		}
	}
	return false
}

type journalStore struct {
	dir  string
	lock *os.File
}

func openJournal(dir, scope string) (*journalStore, journal, bool) {
	if os.MkdirAll(dir, 0700) != nil {
		return nil, journal{}, false
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, journal{}, false
	}
	lock, err := os.OpenFile(filepath.Join(dir, "session.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, journal{}, false
	}
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		lock.Close()
		return nil, journal{}, false
	}
	store := &journalStore{dir, lock}
	state, ok := store.read(scope)
	if !ok {
		store.close()
		return nil, journal{}, false
	}
	return store, state, true
}

func (s *journalStore) read(scope string) (journal, bool) {
	file, err := os.OpenFile(filepath.Join(s.dir, "session.json"), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if os.IsNotExist(err) {
		return journal{Scope: scope}, true
	}
	if err != nil {
		return journal{}, false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return journal{}, false
	}
	var saved journal
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&saved) != nil || decoder.Decode(new(any)) != io.EOF || saved.Scope != scope {
		return journal{}, false
	}
	return saved, true
}

func (s *journalStore) write(state journal) bool {
	file, err := os.CreateTemp(s.dir, ".session-*")
	if err != nil {
		return false
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(state)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil || closeErr != nil || os.Rename(file.Name(), filepath.Join(s.dir, "session.json")) != nil {
		return false
	}
	directory, err := os.Open(s.dir)
	if err != nil {
		return false
	}
	defer directory.Close()
	return directory.Sync() == nil
}

func (s *journalStore) close() {
	// Closing the descriptor releases the lock even on an interrupted process exit.
	s.lock.Close()
}

const archivedAttempts = 100

// archive moves the finished attempt's journal to attempts/<attempt>.json, so
// the journal is kept per attempt while the slot directory stays reusable.
func (s *journalStore) archive(attempt string) bool {
	dir := filepath.Join(s.dir, "attempts")
	if os.MkdirAll(dir, 0700) != nil {
		return false
	}
	name := "unclaimed"
	if identifier.MatchString(attempt) {
		name = attempt
	}
	source := filepath.Join(s.dir, "session.json")
	if _, err := os.Lstat(source); os.IsNotExist(err) {
		return true
	}
	if os.Rename(source, filepath.Join(dir, name+".json")) != nil {
		return false
	}
	s.prune(dir)
	return true
}

func (s *journalStore) prune(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) <= archivedAttempts {
		return
	}
	slices.SortFunc(entries, func(a, b os.DirEntry) int {
		ai, _ := a.Info()
		bi, _ := b.Info()
		if ai == nil || bi == nil {
			return 0
		}
		return ai.ModTime().Compare(bi.ModTime())
	})
	for _, entry := range entries[:len(entries)-archivedAttempts] {
		_ = os.Remove(filepath.Join(dir, entry.Name()))
	}
}

// snapshot keeps a copy of the active journal under attempts/ before a restart rewrites it.
func (s *journalStore) snapshot(attempt string) {
	body, err := os.ReadFile(filepath.Join(s.dir, "session.json"))
	dir := filepath.Join(s.dir, "attempts")
	if err != nil || os.MkdirAll(dir, 0700) != nil || !identifier.MatchString(attempt) {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, attempt+".reconciled.json"), body, 0600)
}
