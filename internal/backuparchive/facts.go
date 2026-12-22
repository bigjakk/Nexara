package backuparchive

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/pbstie"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The facts pass (PORTAL-BACKUP-RESTORE-PLAN.md §8.1) reads the configuration of the backups a
// handed-over machine may be offered, once, and keeps what the checks and the listing need of it
// (backup_facts). It never stores or logs the configuration text: it can hold a plain-text
// cipassword, a container's its environment.
const (
	// factsReadTimeout bounds one extractconfig read, factsStepBudget the reads of one pass.
	factsReadTimeout = 20 * time.Second
	factsStepBudget  = 60 * time.Second
	// factsWriteTimeout bounds a write after a read ran out the step's time.
	factsWriteTimeout = 10 * time.Second
	factsBackoffBase  = time.Hour
	factsBackoffMax   = 24 * time.Hour
)

// CandidateQueries is what Candidates reads. *db.Queries satisfies it.
type CandidateQueries interface {
	ListPortalBackupArchiveCandidates(ctx context.Context, arg db.ListPortalBackupArchiveCandidatesParams) ([]db.ListPortalBackupArchiveCandidatesRow, error)
	ListPortalBackupPBSCandidates(ctx context.Context, arg db.ListPortalBackupPBSCandidatesParams) ([]db.ListPortalBackupPBSCandidatesRow, error)
	ListBackupFactsByVolids(ctx context.Context, arg db.ListBackupFactsByVolidsParams) ([]db.BackupFact, error)
}

// Scope is one portal guest whose backups are wanted, and when its owner's tenure began: nothing
// older than that (plus the clock-skew margin), and nothing of the other kind, is loaded or read.
type Scope struct {
	VMID          int32
	GuestType     string // portal.GuestQemu or portal.GuestLXC
	TenureStarted time.Time
}

// Candidate is a backup of a portal machine's VMID on a chosen storage, with its facts row when one
// exists. The pass and the listing build their candidates here, so they cannot disagree.
type Candidate struct {
	portal.BackupCandidate
	VMID          int32
	ListedThrough string    // an archive's listing's read node
	PBSServerID   uuid.UUID // set for a PBS snapshot
	Fact          *db.BackupFact
}

// Candidates are the backups of vmids on the chosen storages:
//   - A: pve_backup_archives rows whose listing succeeded, of the guest's kind or of no known one;
//   - B: PBS snapshots of the guest's kind on a datastore and namespace that exactly one chosen pbs
//     storage of the cluster reads, their volume built as a restore builds it.
//
// Node-local filtering is the caller's (portal.EligibleBackups); each row says whether it is shared.
func Candidates(ctx context.Context, q CandidateQueries, clusterID uuid.UUID, scopes []Scope, chosen []string) ([]Candidate, error) {
	if len(scopes) == 0 || len(chosen) == 0 {
		return nil, nil
	}
	type scopeRow struct {
		VMID      int32  `json:"vmid"`
		GuestType string `json:"guest_type"`
		Since     int64  `json:"since"`
	}
	sr := make([]scopeRow, 0, len(scopes))
	kindOf := make(map[int32]string, len(scopes))
	for _, sc := range scopes {
		sr = append(sr, scopeRow{VMID: sc.VMID, GuestType: sc.GuestType, Since: sc.TenureStarted.Add(portal.BackupClockSkew).Unix()})
		kindOf[sc.VMID] = sc.GuestType
	}
	scopesJSON, err := json.Marshal(sr)
	if err != nil {
		return nil, fmt.Errorf("encode scopes: %w", err)
	}
	archives, err := q.ListPortalBackupArchiveCandidates(ctx, db.ListPortalBackupArchiveCandidatesParams{
		ClusterID: clusterID, Scopes: scopesJSON, Storages: chosen,
	})
	if err != nil {
		return nil, fmt.Errorf("list archive candidates: %w", err)
	}
	snaps, err := q.ListPortalBackupPBSCandidates(ctx, db.ListPortalBackupPBSCandidatesParams{
		ClusterID: clusterID, Scopes: scopesJSON, Storages: chosen,
	})
	if err != nil {
		return nil, fmt.Errorf("list PBS candidates: %w", err)
	}

	var out []Candidate
	for _, a := range archives {
		if a.GuestType != "" && a.GuestType != kindOf[a.Vmid] {
			continue // an earlier guest's: the VMID was the other kind's then
		}
		out = append(out, Candidate{
			BackupCandidate: portal.BackupCandidate{
				Key:     portal.BackupKey{ClusterID: clusterID, Node: a.Node, Volid: a.Volid, Ctime: a.Ctime, Size: a.Size},
				Storage: a.Storage, GuestType: a.GuestType, Time: time.Unix(a.Ctime, 0), Shared: a.Node == "", Node: a.Node,
				VerifyFailed: a.VerifyState == "failed",
			},
			VMID: a.Vmid, ListedThrough: a.ListedThrough,
		})
	}
	// A server's datastore and namespace read by two chosen pbs storages is ambiguous: neither is offered.
	type place struct {
		server        uuid.UUID
		datastore, ns string
	}
	readers := map[place]map[string]bool{}
	for _, s := range snaps {
		p := place{s.PbsServerID, s.Datastore, s.Namespace}
		if readers[p] == nil {
			readers[p] = map[string]bool{}
		}
		readers[p][s.Storage] = true
	}
	for _, s := range snaps {
		if len(readers[place{s.PbsServerID, s.Datastore, s.Namespace}]) != 1 {
			continue
		}
		vmid, err := strconv.ParseInt(s.BackupID, 10, 32)
		if err != nil {
			continue
		}
		kind := kindOf[int32(vmid)]
		out = append(out, Candidate{
			BackupCandidate: portal.BackupCandidate{
				Key: portal.BackupKey{
					ClusterID: clusterID, Volid: pbstie.SnapshotVolume(s.Storage, portal.PBSBackupType(kind), s.BackupID, s.BackupTime),
					Ctime: s.BackupTime, Size: s.Size,
				},
				Storage: s.Storage, GuestType: kind, Time: time.Unix(s.BackupTime, 0), Shared: true,
				VerifyFailed: s.VerifyState == "failed",
			},
			VMID: int32(vmid), PBSServerID: s.PbsServerID,
		})
	}

	volids := make([]string, 0, len(out))
	for _, c := range out {
		volids = append(volids, c.Key.Volid)
	}
	rows, err := q.ListBackupFactsByVolids(ctx, db.ListBackupFactsByVolidsParams{ClusterID: clusterID, Volids: volids})
	if err != nil {
		return nil, fmt.Errorf("list backup facts: %w", err)
	}
	byKey := make(map[portal.BackupKey]*db.BackupFact, len(rows))
	for i := range rows {
		r := &rows[i]
		byKey[portal.BackupKey{ClusterID: clusterID, Node: r.Node, Volid: r.Volid, Ctime: r.Ctime, Size: r.Size}] = r
	}
	for i := range out {
		if r := byKey[out[i].Key]; r != nil {
			out[i].Fact = r
			out[i].Facts = &portal.FactsRow{State: r.State, UID: r.Uid, GuestType: r.GuestType, Template: r.Template}
		}
	}
	return out, nil
}

// StorageDigest is a stable hash of the settings that decide what a storage points at, so facts
// read through a storage that was pointed elsewhere are dropped. Credentials are not part of it.
func StorageDigest(cfg proxmox.StorageConfig) string {
	h := sha256.New()
	for _, f := range []string{
		cfg.Type, cfg.Server, strconv.Itoa(int(cfg.Port)), cfg.Datastore, cfg.Namespace, cfg.FingerprintPBS,
		cfg.Path, cfg.Export, cfg.Share, cfg.Subdir, cfg.Pool, cfg.FSName, cfg.Volume,
	} {
		h.Write([]byte(f))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// factsBackoff is the wait after the attempts-th failed read: an hour, doubling, at most a day.
func factsBackoff(attempts int) time.Duration {
	d := factsBackoffBase
	for i := 1; i < attempts && d < factsBackoffMax; i++ {
		d *= 2
	}
	return min(d, factsBackoffMax)
}

// factsDue reports whether a candidate's facts should be read now: none yet, a row of another
// layout, or a failed one whose wait is over.
func factsDue(f *db.BackupFact, now time.Time) bool {
	switch {
	case f == nil:
		return true
	case f.State == portal.FactsOK:
		var v struct {
			V int `json:"v"`
		}
		return json.Unmarshal(f.Facts, &v) != nil || v.V != portal.FactsVersion
	}
	return !f.NextTryAt.Valid || !f.NextTryAt.Time.After(now)
}

// ReadFacts reads the facts of the portal machines' backups on the cluster's chosen storages. The
// collector's leader calls it after each periodic archive pass, never an operator's Refresh. It
// never fails the caller: a problem is logged (a volume id at most) and the next pass tries again.
func (inv *Inventory) ReadFacts(ctx context.Context, client Client, clusterID uuid.UUID) {
	if err := inv.factsPassErr(ctx, client, clusterID); err != nil && ctx.Err() == nil {
		inv.logger.Warn("backup facts: the pass failed", "cluster_id", clusterID, "error", err)
	}
}

func (inv *Inventory) factsPassErr(ctx context.Context, client Client, clusterID uuid.UUID) error {
	// Scope first: an install that offers no storage, or has no such record, makes no Proxmox call.
	chosen, err := inv.queries.ListChosenPortalBackupStorages(ctx, clusterID)
	if err != nil {
		return fmt.Errorf("list chosen storages: %w", err)
	}
	records, err := inv.queries.ListPortalBackupRecords(ctx, clusterID)
	if err != nil {
		return fmt.Errorf("list portal guests: %w", err)
	}
	if len(chosen) == 0 || len(records) == 0 {
		// Nothing to read, but a backup that left both inventories still loses its facts: the
		// prune is the database only, so it makes no Proxmox call.
		return inv.pruneFacts(ctx, clusterID)
	}
	scopes := make([]Scope, 0, len(records))
	for _, r := range records {
		scopes = append(scopes, Scope{VMID: r.Vmid, GuestType: r.GuestType, TenureStarted: r.TenureStartedAt})
	}
	cfgs, err := client.ListStorageConfigs(ctx)
	if err != nil {
		return fmt.Errorf("read storage configuration: %w", err)
	}
	if len(cfgs) == 0 {
		return errors.New("the storage configuration came back empty")
	}
	cfgOf := make(map[string]proxmox.StorageConfig, len(cfgs))
	for _, c := range cfgs {
		cfgOf[c.Storage] = c
	}
	digests := map[string]string{}
	for _, s := range chosen {
		cfg, ok := cfgOf[s]
		if !ok {
			continue
		}
		digests[s] = StorageDigest(cfg)
		if _, err := inv.queries.DeleteBackupFactsOfChangedStorage(ctx, db.DeleteBackupFactsOfChangedStorageParams{
			ClusterID: clusterID, Storage: s, Digest: digests[s],
		}); err != nil {
			return fmt.Errorf("drop facts of a changed storage: %w", err)
		}
	}

	cands, err := Candidates(ctx, inv.queries, clusterID, scopes, chosen)
	if err != nil {
		return err
	}
	if err := inv.readFacts(ctx, client, clusterID, cands, cfgOf, digests, chosen); err != nil {
		return err
	}
	return inv.pruneFacts(ctx, clusterID)
}

// readFacts reads the due candidates one at a time, newest first, each bounded and the whole step
// too: what is left waits for the next pass.
func (inv *Inventory) readFacts(ctx context.Context, client Client, clusterID uuid.UUID, cands []Candidate,
	cfgOf map[string]proxmox.StorageConfig, digests map[string]string, chosen []string,
) error {
	now := inv.now()
	var due []Candidate
	for _, c := range cands {
		if factsDue(c.Fact, now) {
			due = append(due, c)
		}
	}
	if len(due) == 0 {
		return nil
	}
	slices.SortStableFunc(due, func(a, b Candidate) int { return cmp.Compare(b.Key.Ctime, a.Key.Ctime) })
	nodes, err := inv.queries.ListNodesByCluster(ctx, clusterID)
	if err != nil {
		return fmt.Errorf("list nodes: %w", err)
	}
	pools, err := inv.queries.ListStoragePoolsByCluster(ctx, clusterID)
	if err != nil {
		return fmt.Errorf("list storage pools: %w", err)
	}
	servers, err := inv.queries.ListActivePBSServers(ctx)
	if err != nil {
		return fmt.Errorf("list PBS servers: %w", err)
	}
	var chosenPBS []proxmox.StorageConfig
	for _, s := range chosen {
		if cfg, ok := cfgOf[s]; ok && cfg.Type == "pbs" {
			chosenPBS = append(chosenPBS, cfg)
		}
	}

	stepCtx, cancel := context.WithTimeout(ctx, inv.factsStep)
	defer cancel()
	// A read stopped at its limit probably still runs in the node's pvedaemon, which has three
	// workers: after one timeout on a storage, its other backups wait for the next pass.
	skip := map[string]bool{}
	for _, c := range due {
		if stepCtx.Err() != nil {
			return nil
		}
		if skip[c.Storage] {
			continue
		}
		node := ""
		if c.PBSServerID == uuid.Nil {
			node = ReadNode(c.Storage, c.Node, c.ListedThrough, nodes, pools)
		} else {
			node = pbsReadNode(c, cfgOf[c.Storage], chosenPBS, servers, nodes, pools)
		}
		if node == "" {
			inv.recordFacts(ctx, clusterID, c, digests, nil, portal.FactsUnreadable, now)
			continue
		}
		facts, state := inv.readOne(stepCtx, client, node, c)
		// Cut off by the step's budget rather than its own limit: no verdict, so it stays due, with no
		// attempt counted.
		if ctx.Err() != nil || (state != portal.FactsOK && stepCtx.Err() != nil) {
			return nil
		}
		if state == portal.FactsTimedOut {
			skip[c.Storage] = true
		}
		inv.recordFacts(ctx, clusterID, c, digests, facts, state, now)
	}
	return nil
}

// readOne reads one backup's configuration through node and reduces it to facts at once: the text
// and the parsed configuration go out of scope here. facts is nil unless the state is ok.
func (inv *Inventory) readOne(ctx context.Context, client Client, node string, c Candidate) (facts *portal.BackupFacts, state string) {
	readCtx, cancel := context.WithTimeout(ctx, inv.factsRead)
	text, err := client.ExtractBackupConfig(readCtx, node, c.Key.Volid)
	timedOut := errors.Is(readCtx.Err(), context.DeadlineExceeded)
	cancel()
	switch {
	case err != nil && timedOut:
		return nil, portal.FactsTimedOut
	case err != nil:
		return nil, portal.FactsUnreadable
	}
	cfg, err := portal.ParseBackupConfig(text)
	if err != nil {
		return nil, portal.FactsUnreadable
	}
	f := portal.FactsFromConfig(cfg, c.GuestType)
	return &f, portal.FactsOK
}

// pbsReadNode is an online node where the storage is active and may read the snapshot's datastore
// and namespace, and where exactly the storage of the candidate is the one a restore would choose
// for the server. "" when there is none.
func pbsReadNode(c Candidate, cfg proxmox.StorageConfig, chosenPBS []proxmox.StorageConfig, servers []db.PbsServer,
	nodes []db.Node, pools []db.StoragePool,
) string {
	i := slices.IndexFunc(servers, func(s db.PbsServer) bool { return s.ID == c.PBSServerID })
	if i < 0 || cfg.Storage == "" {
		return ""
	}
	names := make([]string, 0, len(nodes))
	for _, n := range nodes {
		if n.Status == "online" {
			names = append(names, n.Name)
		}
	}
	slices.Sort(names)
	for _, n := range names {
		if !ActiveOn(c.Storage, n, nodes, pools) {
			continue
		}
		ch := pbstie.ChooseStorage(chosenPBS, servers[i], servers, cfg.Datastore, cfg.Namespace, n)
		if ch.Verdict == pbstie.Chosen && ch.Storage == c.Storage {
			return n
		}
	}
	return ""
}

// recordFacts writes a read's outcome. facts is nil for a failure, which backs off.
func (inv *Inventory) recordFacts(ctx context.Context, clusterID uuid.UUID, c Candidate, digests map[string]string,
	facts *portal.BackupFacts, state string, now time.Time,
) {
	arg := db.UpsertBackupFactsParams{
		ClusterID: clusterID, Node: c.Key.Node, Storage: c.Storage, Volid: c.Key.Volid, Ctime: c.Key.Ctime, Size: c.Key.Size,
		StorageDigest: digests[c.Storage], State: state, GuestType: c.GuestType, Facts: json.RawMessage(`{}`),
	}
	if facts != nil {
		raw, err := json.Marshal(facts)
		if err != nil {
			return
		}
		arg.Facts, arg.Uid, arg.GuestType, arg.Template = raw, facts.UID, facts.GuestType, facts.Template
	} else {
		attempts := 1
		if c.Fact != nil {
			attempts = int(c.Fact.Attempts) + 1
		}
		arg.Attempts = int32(min(attempts, 1<<20))
		arg.NextTryAt = pgtype.Timestamptz{Time: now.Add(factsBackoff(attempts)), Valid: true}
	}
	// A read that ran out the step's time must still be written.
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), factsWriteTimeout)
	defer cancel()
	if err := inv.queries.UpsertBackupFacts(wctx, arg); err != nil {
		inv.logger.Warn("backup facts: could not record a read", "cluster_id", clusterID, "volid", c.Key.Volid, "state", state)
		return
	}
	if facts == nil {
		inv.logger.Debug("backup facts: a backup could not be read", "cluster_id", clusterID, "volid", c.Key.Volid, "state", state)
	}
}

// pruneFacts drops the cluster's facts rows whose backup is in neither inventory.
func (inv *Inventory) pruneFacts(ctx context.Context, clusterID uuid.UUID) error {
	all, err := inv.queries.ListBackupFactsIDs(ctx, clusterID)
	if err != nil || len(all) == 0 {
		return wrapFacts("list facts", err)
	}
	live := map[uuid.UUID]bool{}
	inArchives, err := inv.queries.ListBackupFactsInArchives(ctx, clusterID)
	if err != nil {
		return wrapFacts("match facts to archives", err)
	}
	for _, id := range inArchives {
		live[id] = true
	}
	inPBS, err := inv.queries.ListBackupFactsCandidatesInPBS(ctx, clusterID)
	if err != nil {
		return wrapFacts("match facts to snapshots", err)
	}
	for _, r := range inPBS {
		// The row's storage is the volume's prefix: build the volume as the restore does and compare.
		storage, _, _ := strings.Cut(r.Volid, ":")
		if pbstie.SnapshotVolume(storage, r.BackupType, r.BackupID, r.BackupTime) == r.Volid {
			live[r.ID] = true
		}
	}
	gone := make([]uuid.UUID, 0)
	for _, id := range all {
		if !live[id] {
			gone = append(gone, id)
		}
	}
	if len(gone) == 0 {
		return nil
	}
	_, err = inv.queries.DeleteBackupFactsByIDs(ctx, db.DeleteBackupFactsByIDsParams{ClusterID: clusterID, Ids: gone})
	return wrapFacts("drop facts", err)
}

func wrapFacts(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", what, err)
}
