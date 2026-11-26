package proxmox

import "encoding/json"

// PBSJobConfig is one job as a PBS config read answers it (GET
// /config/verify/{id}, /config/prune/{id}): each option under PBS's own name,
// so what is read can be written back as it was, and the digest of the job's
// configuration file, which PBS sets beside the data and a change sends back.
type PBSJobConfig struct {
	Config map[string]json.RawMessage `json:"config"`
	Digest string                     `json:"digest"`
}
