package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

// RRDStep is one step of a Proxmox rrddata answer: "time" (epoch seconds) and
// every numeric series Proxmox holds for that step, under its own name (cpu,
// memused, netin, ...). A series Proxmox leaves out for a step with no value
// is absent from the map; a value that is not a number is dropped.
type RRDStep map[string]float64

// getRRD reads an rrddata path with timeframe ("hour", "day", "week", "month"
// or "year") consolidated by cf ("AVERAGE" or "MAX"; empty sends none, which
// Proxmox reads as AVERAGE). The node answers from its rrdcached, which holds
// every node's RRD, so the call is not proxied.
func (c *Client) getRRD(ctx context.Context, path, timeframe, cf string) ([]RRDStep, error) {
	q := url.Values{}
	q.Set("timeframe", timeframe)
	if cf != "" {
		q.Set("cf", cf)
	}
	var raw []map[string]any
	if err := c.do(ctx, path+"/rrddata?"+q.Encode(), &raw); err != nil {
		return nil, err
	}
	steps := make([]RRDStep, 0, len(raw))
	for _, in := range raw {
		step := make(RRDStep, len(in))
		for k, v := range in {
			if n, ok := v.(float64); ok {
				step[k] = n
			}
		}
		if _, ok := step["time"]; ok {
			steps = append(steps, step)
		}
	}
	return steps, nil
}

// GetNodeRRD returns a node's RRD history (Sys.Audit on /nodes/{node}).
func (c *Client) GetNodeRRD(ctx context.Context, node, timeframe, cf string) ([]RRDStep, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	steps, err := c.getRRD(ctx, "/nodes/"+url.PathEscape(node), timeframe, cf)
	if err != nil {
		return nil, fmt.Errorf("get node %s rrddata: %w", node, err)
	}
	return steps, nil
}

// GetGuestRRD returns a guest's RRD history; kind is "qemu" or "lxc"
// (VM.Audit on /vms/{vmid}).
func (c *Client) GetGuestRRD(ctx context.Context, node, kind string, vmid int, timeframe, cf string) ([]RRDStep, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	if err := validateVMID(vmid); err != nil {
		return nil, err
	}
	if kind != "qemu" && kind != "lxc" {
		return nil, fmt.Errorf("get %s %d rrddata: unknown guest kind", kind, vmid)
	}
	steps, err := c.getRRD(ctx, "/nodes/"+url.PathEscape(node)+"/"+kind+"/"+strconv.Itoa(vmid), timeframe, cf)
	if err != nil {
		return nil, fmt.Errorf("get %s %d rrddata on %s: %w", kind, vmid, node, err)
	}
	return steps, nil
}
