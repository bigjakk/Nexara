package handlers

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// This file is the Phase 3 enforcement layer for Proxmox task tracking. It uses
// static analysis (go/ast) — no database, no running server — so it executes as
// part of the normal `go test ./internal/api/handlers/...` run and fails CI the
// moment a handler diverges from the canonical task-tracking / audit path.
//
// See TASK_TRACKING_RFC.md §9 and CLAUDE.md ("Dispatching a Proxmox task").

// upidMethods are the proxmox *Client methods that dispatch a Proxmox task and
// return its UPID (signature `(string, error)` where the string is the UPID).
//
// Any handler that CAPTURES the UPID from one of these MUST record it via
// handlers.TrackTask — enforced by TestGuard_AllUPIDDispatchersTrackTask.
//
// Keep this in sync with internal/proxmox: TestGuard_UPIDMethodListInSync fails
// if a new `(string, error)` *Client method appears that is classified in
// neither this set nor nonUPIDStringMethods.
var upidMethods = map[string]bool{
	// Realm sync (client_access_realms.go)
	"SyncAccessRealm": true,
	// Guests (internal/proxmox/client_guests.go)
	"StartVM": true, "StopVM": true, "ShutdownVM": true, "RebootVM": true,
	"ResetVM": true, "SuspendVM": true, "ResumeVM": true, "CloneVM": true,
	"DestroyVM": true, "ConvertVMToTemplate": true,
	"StartCT": true, "StopCT": true, "ShutdownCT": true, "RebootCT": true,
	"SuspendCT": true, "ResumeCT": true, "CloneCT": true, "DestroyCT": true,
	"ConvertCTToTemplate": true,
	"MigrateCT":           true, "MigrateVM": true, "MoveDisk": true, "MoveCTVolume": true,
	"ReassignVMDisk": true, "ReassignCTVolume": true, "ImportVMDisk": true,
	"ResizeDisk": true, "ResizeCTDisk": true,
	"RestoreVM": true, "RestoreCT": true,
	"CreateVMSnapshot": true, "DeleteVMSnapshot": true, "RollbackVMSnapshot": true,
	"CreateCTSnapshot": true, "DeleteCTSnapshot": true, "RollbackCTSnapshot": true,
	"CreateVM": true, "CreateCT": true,
	"RemoteMigrateVM": true, "RemoteMigrateCT": true,
	"VMPowerAction": true,
	"CTPowerAction": true,

	// Nodes (internal/proxmox/client_nodes.go)
	"CreateNodeZFSPool": true, "DeleteNodeZFSPool": true,
	"CreateNodeLVM": true, "DeleteNodeLVM": true,
	"CreateNodeLVMThin": true, "DeleteNodeLVMThin": true,
	"CreateNodeDirectory": true, "DeleteNodeDirectory": true, "InitializeGPT": true, "WipeDisk": true,
	"NodeBulkAction": true, "ClusterBulkAction": true, "ServiceAction": true, "RefreshNodeAptIndex": true,
	"OrderNodeCertificate": true, "RenewNodeCertificate": true, "RevokeNodeCertificate": true,

	// Ceph (internal/proxmox/client_storage.go). Note the OSD in/out mon
	// commands are NOT here: they return no UPID, so their handlers AuditLog.
	"CephServiceAction": true, "CreateCephService": true, "DestroyCephService": true,
	"CreateCephFS": true, "DestroyCephFS": true,
	"CreateCephPool": true, "DeleteCephPool": true, "SetCephPool": true,
	"SetCephFlags":           true,
	"CephRestartBulkCluster": true,
	"CephRestartBulkNode":    true,

	// Replication / storage / backup / acme
	"TriggerReplication":   true,
	"UploadToStorage":      true,
	"DeleteStorageContent": true,
	"PruneStorageBackups":  true,
	"PullOCIImage":         true,
	"DownloadURLToStorage": true,
	"DownloadAppliance":    true,
	"TriggerBackup":        true,
	"CreateACMEAccount":    true,
	"UpdateACMEAccount":    true,
	"DeleteACMEAccount":    true,
	"ApplySDN":             true,
	"ApplyNetworkConfig":   true,

	// RunBackupJob is the one entry that does not return (string, error): it
	// starts a vzdump task on each of several nodes and returns a
	// *BackupJobRun holding every UPID. It stays listed because this set is
	// what the per-function rule keys on, so the handler that calls it must
	// still TrackTask — once per task, which the rule cannot count and
	// TestRunBackupJobTracksEveryTaskOnItsOwnNode (internal/api) asserts.
	// TestGuard_UPIDMethodListInSync cannot see a method of this shape, so a
	// second multi-UPID method has to be added here by hand.
	"RunBackupJob": true,
}

// nonUPIDStringMethods are proxmox *Client methods that return `(string, error)`
// but whose string is NOT a task UPID, so handlers need not TrackTask them. They
// exist only to keep TestGuard_UPIDMethodListInSync exhaustive.
var nonUPIDStringMethods = map[string]bool{
	"GetNodeAptChangelog":   true, // returns package changelog text
	"GetNodeAptTermlog":     true, // returns an apt transaction's terminal output
	"ExtractBackupConfig":   true, // returns the guest configuration a backup holds
	"GetACMETOS":            true, // returns the ACME Terms-of-Service URL
	"GetNodeReport":         true, // returns the pvereport bundle text, generated synchronously
	"GetNodeNetworkChanges": true, // returns the diff text of a node's staged interfaces.new
	"WakeNode":              true, // returns the MAC the Wake-on-LAN packet was sent to
	"RunMonitorCommand":     true, // returns what a QEMU monitor command printed
	"GetCephConfigRaw":      true, // returns the text of ceph.conf
	"GetCephCrush":          true, // returns the CRUSH map text

	// returns the digest of a node's config file, read for the save check
	"GetNodeConfigDigest": true,
	// returns a realm's sync_attributes, read for what its sync maps
	"GetRealmSyncAttributes": true, "GetRealmSyncDefaults": true,
	// returns the guest's hostname as its agent reports it
	"GetGuestAgentHostName": true,
	// returns the SDN lock's token, a credential
	"AcquireSDNLock": true,
}

// pbsUPIDMethods are the *proxmox.PBSClient methods that start a PBS task and return its UPID.
// A handler that calls one MUST record it through trackPBSTask (TestGuard_AllPBSUPIDDispatchersTrackTask),
// the PBS twin of TrackTask. A group that adds a PBS UPID call adds its name here. The guard matches by
// name whatever the receiver, so this set and upidMethods must stay disjoint.
var pbsUPIDMethods = map[string]bool{
	"TriggerGC": true, "RunSyncJob": true, "RunVerifyJob": true, "RunPruneJob": true,
	"MoveNamespace": true, "MoveBackupGroup": true, "StartVerify": true, "StartPruneDatastore": true,
	"OrderPBSCertificate": true, "RenewPBSCertificate": true,
	"RegisterPBSACMEAccount": true, "UpdatePBSACMEAccount": true, "DeactivatePBSACMEAccount": true,
	// C: disks
	"InitPBSDiskGPT": true, "WipePBSDisk": true, "CreatePBSDirectory": true, "CreatePBSZpool": true,
	"ReloadNetwork": true,
	// C: realms
	"SyncRealm": true,
	// C: datastores (CB3 create and remove, CB5 S3 refresh)
	"CreatePBSDatastore": true, "DeletePBSDatastore": true, "RefreshPBSS3Datastore": true,
	// B: admin (BA1 RunServiceCommand, BA3 UpdateAptDatabase)
	"RunServiceCommand": true, "UpdateAptDatabase": true,
	// DX: one-off sync (DX2)
	"PullDatastore": true, "PushDatastore": true,
	// D: removable datastores (DM1)
	"MountPBSDatastore": true, "UnmountPBSDatastore": true,
}

// pbsNonUPIDStringMethods are *proxmox.PBSClient methods returning (string, error) whose string is not a
// task UPID; they keep TestGuard_UPIDMethodListInSync exhaustive for PBS.
var pbsNonUPIDStringMethods = map[string]bool{
	"CreateNamespace":  true, // the namespace PBS made
	"GetAptChangelog":  true, // a package's changelog text
	"GetGroupNotes":    true, // a group's note
	"GetSnapshotNotes": true, // a snapshot's note
	"GetPBSACMETOS":    true, // an ACME directory's terms of service URL
	"GetReport":        true, // the server's system report text
	"GetIdentity":      true, // the server's instance id
	"GetAptTermlog":    true, // a transaction's terminal log text
}

// parseGoFiles parses every non-test .go file in dir into *ast.File. It uses
// Glob + ParseFile (not the deprecated parser.ParseDir/ast.Package) so it stays
// clean under staticcheck SA1019. Each file is parsed once per test binary, with
// positions in the one shared FileSet; callers only read the trees.
func parseGoFiles(t *testing.T, dir string) (*token.FileSet, []*ast.File) {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatalf("glob %s: %v", dir, err)
	}
	var files []*ast.File
	for _, m := range matches {
		if strings.HasSuffix(m, "_test.go") {
			continue
		}
		f, err := guardParsed(m)
		if err != nil {
			t.Fatalf("parse %s: %v", m, err)
		}
		files = append(files, f)
	}
	if len(files) == 0 {
		t.Fatalf("no source files parsed in %s", dir)
	}
	return guardFset, files
}

// guardParsed is path parsed once per test binary, positions in guardFset. About
// thirty guards read this package's source, test files included; each used to parse
// all of it again.
func guardParsed(path string) (*ast.File, error) {
	v, _ := guardParsedFiles.LoadOrStore(path, &guardParsedFile{})
	e := v.(*guardParsedFile)
	e.once.Do(func() { e.file, e.err = parser.ParseFile(guardFset, path, nil, parser.SkipObjectResolution) })
	return e.file, e.err
}

// guardEach runs fn over paths, a few at a time, and returns the first error in path
// order: the whole-tree scans parse hundreds of files and are most of their own time.
func guardEach(paths []string, fn func(i int, path string) error) error {
	errs := make([]error, len(paths))
	var wg sync.WaitGroup
	workers := make(chan struct{}, min(runtime.GOMAXPROCS(0), 8))
	for i, path := range paths {
		wg.Add(1)
		workers <- struct{}{}
		go func() {
			defer func() { <-workers; wg.Done() }()
			errs[i] = fn(i, path)
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

type guardParsedFile struct {
	once sync.Once
	file *ast.File
	err  error
}

var (
	guardFset        = token.NewFileSet()
	guardParsedFiles sync.Map // path → *guardParsedFile
)

// callName returns the bare identifier of a call's function, handling both
// `Foo(...)` (ast.Ident) and `pkg.Foo(...)` / `x.Foo(...)` (ast.SelectorExpr).
func callName(call *ast.CallExpr) string {
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		return fn.Name
	case *ast.SelectorExpr:
		return fn.Sel.Name
	}
	return ""
}

// TestGuard_AllUPIDDispatchersTrackTask enforces the core rule: any function in package handlers that
// dispatches a Proxmox task (calls a known UPID-returning client method) must also call TrackTask in
// the same function. "Dispatches" means ANY call to a upidMethod, captured, passed, returned or
// discarded with `_, _ =`: discarding the UPID is not a way out, since a destructive op (DestroyVM,
// WipeDisk, ...) could then skip both the audit log and task_history and pass CI. The only escape is the
// documented exempt list below. By design the check is per-function, not per-UPID: a function that
// dispatches several tasks is satisfied by one TrackTask.
func TestGuard_AllUPIDDispatchersTrackTask(t *testing.T) {
	fset, files := parseGoFiles(t, ".")

	// Functions that dispatch a UPID but legitimately must not TrackTask. Keep
	// this tiny and documented — it is the ONLY sanctioned way to skip tracking.
	exempt := map[string]string{
		// convertCloneToTemplate (VMHandler + ContainerHandler) runs in the
		// background after a clone whose own task the Clone handler already
		// tracks; it converts the fresh copy to a template and intentionally
		// discards that secondary UPID.
		"convertCloneToTemplate": "background template conversion of an already-tracked clone",
	}

	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			if !dispatchesWithoutTracking(fn, upidMethods, "TrackTask") {
				continue
			}
			if _, ok := exempt[fn.Name.Name]; ok {
				continue
			}
			pos := fset.Position(fn.Pos())
			t.Errorf("%s: %q dispatches a Proxmox task (UPID-returning client call) but never "+
				"calls TrackTask.\n\tRecord it via handlers.TrackTask. If it is an intentional "+
				"fire-and-forget secondary op, add the function to the documented exempt list in "+
				"this test.", pos, fn.Name.Name)
		}
	}
}

// dispatchesWithoutTracking reports whether fn calls a method of dispatchers and never calls tracker.
func dispatchesWithoutTracking(fn *ast.FuncDecl, dispatchers map[string]bool, tracker string) bool {
	var dispatches, tracks bool
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			switch name := callName(call); {
			case dispatchers[name]:
				dispatches = true
			case name == tracker:
				tracks = true
			}
		}
		return true
	})
	return dispatches && !tracks
}

// TestGuard_AllPBSUPIDDispatchersTrackTask is the rule above for PBS: a function that calls a
// pbsUPIDMethods name calls trackPBSTask. Its fixture is the anti-vacuity row: a handler calling
// RunSyncJob with only auditPBS is flagged, so the guard cannot pass by seeing no PBS call at all.
func TestGuard_AllPBSUPIDDispatchersTrackTask(t *testing.T) {
	flagged := func(src string) bool {
		f, err := parser.ParseFile(token.NewFileSet(), "fixture.go", src, 0)
		if err != nil {
			t.Fatalf("fixture: %v", err)
		}
		return dispatchesWithoutTracking(f.Decls[0].(*ast.FuncDecl), pbsUPIDMethods, "trackPBSTask")
	}
	if !flagged(`package p; func H() { client.RunSyncJob(ctx, id); h.auditPBS(c) }`) {
		t.Fatal("a PBS dispatcher that only audits is not flagged: the guard sees no PBS call")
	}
	if flagged(`package p; func H() { client.RunSyncJob(ctx, id); h.trackPBSTask(c, p) }`) {
		t.Fatal("a PBS dispatcher that tracks is flagged")
	}

	fset, files := parseGoFiles(t, ".")
	for _, file := range files {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil && dispatchesWithoutTracking(fn, pbsUPIDMethods, "trackPBSTask") {
				t.Errorf("%s: %q starts a PBS task but never calls trackPBSTask — record it there.", fset.Position(fn.Pos()), fn.Name.Name)
			}
		}
	}
}

// TestGuard_PBSAndPVEUPIDNamesAreDisjoint: the guards match calls by name, whatever the receiver, so a
// name in both sets would demand both trackers of one call.
func TestGuard_PBSAndPVEUPIDNamesAreDisjoint(t *testing.T) {
	for name := range pbsUPIDMethods {
		if upidMethods[name] || nonUPIDStringMethods[name] {
			t.Errorf("%s is a PBS and a PVE client method name; rename one", name)
		}
	}
	for name := range pbsNonUPIDStringMethods {
		if upidMethods[name] || nonUPIDStringMethods[name] {
			t.Errorf("%s is a PBS and a PVE client method name; rename one", name)
		}
	}
}

// sanctionedAuditEntryPoints are the only functions permitted to carry an
// audit-log name. AuditLog reads the actor from the request; AuditLogAs takes it
// explicitly, for authentication events audited where c.Locals("user_id") is not
// set. Both live in common.go and share one body.
var sanctionedAuditEntryPoints = map[string]bool{
	"AuditLog":   true,
	"AuditLogAs": true,
}

// TestGuard_NoHandlerAuditLogWrappers enforces the "empty allowlist": exactly one audit path, the shared
// helpers in common.go; per-handler wrappers diverged in signature and forked it. The match is on the
// name containing "auditlog" anywhere, case-insensitively: the old "auditLog" prefix rule let
// `authAuditLog` through for the life of the syslog feature, writing its row with a direct
// InsertAuditLog that never reached the WS event or the syslog forwarder, so `login`, `logout` and
// `password_changed`, the events a SIEM is deployed to collect, were never forwarded. parseGoFiles
// skips _test.go, so this test's own name does not match itself.
func TestGuard_NoHandlerAuditLogWrappers(t *testing.T) {
	fset, files := parseGoFiles(t, ".")
	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if sanctionedAuditEntryPoints[fn.Name.Name] {
				continue
			}
			// Nor may a handler write the row itself, wrapper or not (OIDC's callback did).
			ast.Inspect(fn, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "InsertAuditLog" {
					t.Errorf("%s: %s inserts an audit row directly — call handlers.AuditLog or AuditLogAs, "+
						"which publish and forward it", fset.Position(sel.Pos()), fn.Name.Name)
				}
				return true
			})
			if !strings.Contains(strings.ToLower(fn.Name.Name), "auditlog") {
				continue
			}
			pos := fset.Position(fn.Pos())
			t.Errorf("%s: %q is a per-handler audit wrapper — call the shared handlers.AuditLog, "+
				"handlers.AuditLogAs (when the actor cannot be read from the request), or "+
				"handlers.TrackTask (for UPID-bearing tasks) directly instead.\n"+
				"\tA wrapper that inserts its own row skips the audit_entry event and the syslog "+
				"forward, which is how auth events went unforwarded.", pos, fn.Name.Name)
		}
	}
}

// TestGuard_UPIDMethodListInSync is the drift guard: it parses internal/proxmox
// and asserts every exported *Client method returning `(string, error)` is
// classified in upidMethods or nonUPIDStringMethods. A newly-added dispatch
// method that nobody classified fails here — forcing the next author to decide
// whether handlers must TrackTask it, instead of silently skipping tracking
// (the exact gap that let acme.go and node-evacuate slip through Phase 2).
func TestGuard_UPIDMethodListInSync(t *testing.T) {
	_, files := parseGoFiles(t, filepath.FromSlash("../../proxmox"))
	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || !fn.Name.IsExported() {
				continue
			}
			if !returnsStringError(fn.Type) {
				continue
			}
			name := fn.Name.Name
			if isReceiver(fn.Recv, "PBSClient") {
				if !pbsUPIDMethods[name] && !pbsNonUPIDStringMethods[name] {
					t.Errorf("proxmox.*PBSClient.%s returns (string, error) but is classified in neither "+
						"pbsUPIDMethods nor pbsNonUPIDStringMethods (tracktask_guard_test.go).\n"+
						"\tIf it returns a task UPID, add it to pbsUPIDMethods and trackPBSTask it in the handler.", name)
				}
				continue
			}
			if !isClientReceiver(fn.Recv) {
				continue
			}
			if upidMethods[name] || nonUPIDStringMethods[name] {
				continue
			}
			t.Errorf("proxmox.*Client.%s returns (string, error) but is classified in neither "+
				"upidMethods nor nonUPIDStringMethods (tracktask_guard_test.go).\n"+
				"\tIf it returns a task UPID, add it to upidMethods and TrackTask it in the handler; "+
				"otherwise add it to nonUPIDStringMethods.", name)
		}
	}
}

// isClientReceiver reports whether a method's receiver is Client or *Client.
func isClientReceiver(recv *ast.FieldList) bool { return isReceiver(recv, "Client") }

// isReceiver reports whether a method's receiver is the named type or a pointer to it.
func isReceiver(recv *ast.FieldList, typeName string) bool {
	if recv == nil || len(recv.List) == 0 {
		return false
	}
	expr := recv.List[0].Type
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	id, ok := expr.(*ast.Ident)
	return ok && id.Name == typeName
}

// returnsStringError reports whether a function's results are exactly
// (string, error), covering both unnamed `(string, error)` and named
// `(upid string, err error)` result lists.
func returnsStringError(ft *ast.FuncType) bool {
	if ft.Results == nil || len(ft.Results.List) != 2 {
		return false
	}
	isIdent := func(e ast.Expr, name string) bool {
		id, ok := e.(*ast.Ident)
		return ok && id.Name == name
	}
	return isIdent(ft.Results.List[0].Type, "string") && isIdent(ft.Results.List[1].Type, "error")
}
