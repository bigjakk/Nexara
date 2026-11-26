package api

import "github.com/bigjakk/nexara/internal/api/handlers"

// registerPBSSyncEndpoints declares the routes of a PBS server's sync jobs
// beyond their collected list and their run (registerBackupEndpoints): a job's
// configuration, and the remotes a job syncs with. Like every route under
// /pbs-servers/:pbs_id each gates through requirePBSPerm.
func registerPBSSyncEndpoints(reg *Registry, h *handlers.BackupHandler) {}
