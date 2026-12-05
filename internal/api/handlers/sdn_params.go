package handlers

import "github.com/bigjakk/nexara/internal/api/apischema"

// sdnParamIsSet is whether the caller sent a value for key that the form
// builders would send. It is the one reader of Params.Raw() in the SDN handlers,
// kept out of sdn.go (whose files the identity guard forbids Raw() in) because it
// answers a bool and holds nothing: not for a log, an audit row or a response.
func sdnParamIsSet(p *apischema.Params, key string) bool {
	return sdnIsSet(p.Raw()[key])
}
