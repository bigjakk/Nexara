package api

import "github.com/bigjakk/nexara/internal/api/handlers"

// registerPBSJobEndpoints declares the routes of a PBS server's verify and
// prune jobs beyond their lists and a verify job's run
// (registerBackupEndpoints): a job's configuration, and a prune job's run. Like
// every route under /pbs-servers/:pbs_id each gates through requirePBSPerm.
func registerPBSJobEndpoints(reg *Registry, h *handlers.BackupHandler) {}
