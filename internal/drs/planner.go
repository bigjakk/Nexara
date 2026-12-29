package drs

import (
	"cmp"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sort"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// minImprovement is the least drop in imbalance a simulated move must make to
// count. A lone guest has the same imbalance wherever it sits (√2 on three
// nodes), yet map order and unequal node sizes can score one placement a few
// ULPs lower; taking that as a gain live-migrates the guest for nothing.
const minImprovement = 1e-9

// minPlanGain is the least a whole plan must lower the imbalance to be worth its
// migrations. Without it a cluster with too few guests to even out has them moved
// in every evaluation. It is not asked of each move: on a big cluster one move is
// worth far less than this, and the twenty of a plan are not.
const minPlanGain = 0.01

// Plan generates migration recommendations greedily: each step takes the one
// allowed move that lowers the imbalance most, until it is within the threshold
// or no move helps. A plan that gains less than minPlanGain is dropped.
func Plan(
	scores map[string]NodeScore,
	nodeWorkloads map[string][]Workload,
	nodeEntries map[string]proxmox.NodeListEntry,
	rules []Rule,
	weights Weights,
	threshold float64,
	logger *slog.Logger,
) []Recommendation {
	if len(scores) < 2 {
		return nil
	}

	// Work with mutable copies.
	currentScores := maps.Clone(scores)
	currentWorkloads := make(map[string][]Workload, len(nodeWorkloads))
	for k, v := range nodeWorkloads {
		currentWorkloads[k] = slices.Clone(v)
	}

	var recommendations []Recommendation
	maxIterations := 20 // safety limit

	for i := 0; i < maxIterations; i++ {
		if CalculateImbalance(currentScores) <= threshold {
			break
		}

		move, index, ok := bestMove(currentScores, currentWorkloads, nodeEntries, rules, weights, logger)
		if !ok {
			break // no valid migration found in any pair
		}
		source, target := move.SourceNode, move.TargetNode

		// The scores before this move, not the ones the run began with: they are
		// what motivated it.
		move.Reason = fmt.Sprintf(
			"rebalance: node %s score %.3f -> move %s %d to %s (score %.3f)",
			source, currentScores[source].Score, move.VMType, move.VMID, target, currentScores[target].Score,
		)

		w := currentWorkloads[source][index]
		w.Node = target
		currentWorkloads[source] = slices.Delete(currentWorkloads[source], index, index+1)
		currentWorkloads[target] = append(currentWorkloads[target], w)
		currentScores[source] = ScoreNode(nodeEntries[source], currentWorkloads[source], weights)
		currentScores[target] = ScoreNode(nodeEntries[target], currentWorkloads[target], weights)

		recommendations = append(recommendations, move)
	}

	before, after := CalculateImbalance(scores), CalculateImbalance(currentScores)
	if len(recommendations) > 0 && before-after < minPlanGain {
		logger.Debug("DRS planner: plan dropped, it gains too little",
			"moves", len(recommendations), "before", fmt.Sprintf("%.4f", before), "after", fmt.Sprintf("%.4f", after))
		return nil
	}

	return collapseHops(recommendations)
}

// bestMove returns the allowed move that lowers the imbalance most, and the
// guest's index in workloads[SourceNode]; ok is false when none lowers it by
// minImprovement. Taking the first move that helps instead migrated guests for
// next to nothing: a barely useful one came up first, and a second had to finish
// what one better move would have done. It sorts each node's guests in place, and
// the index is into that order.
//
// Pinned guests (PCI/USB passthrough, containers when include_containers is off,
// etc.) are never chosen, but they stay in workloads: they count toward their
// node's score, and the rules still see them, so a movable VM is not placed onto
// the node of its pinned anti-affinity partner.
func bestMove(
	scores map[string]NodeScore,
	workloads map[string][]Workload,
	nodeEntries map[string]proxmox.NodeListEntry,
	rules []Rule,
	weights Weights,
	logger *slog.Logger,
) (best Recommendation, index int, ok bool) {
	before := CalculateImbalance(scores)
	simulated := maps.Clone(scores)

	// Of two equally good moves the first is taken, and Proxmox lists guests in no
	// fixed order, so put the largest contributors first.
	for _, wl := range workloads {
		slices.SortStableFunc(wl, func(a, b Workload) int {
			return cmp.Compare(estimateWorkloadImpact(b, weights), estimateWorkloadImpact(a, weights))
		})
	}

	for _, pair := range findSourceTargetPairs(scores) {
		source, target := pair[0], pair[1]
		sourceEntry, haveSource := nodeEntries[source]
		targetEntry, haveTarget := nodeEntries[target]
		if !haveSource || !haveTarget {
			continue // without its size a node would score 0, the most attractive target there is
		}
		sourceCPU, sourceMem := workloadTotals(workloads[source])
		targetCPU, targetMem := workloadTotals(workloads[target])

		for j, w := range workloads[source] {
			if w.Pinned {
				continue
			}

			cpu := w.CPUUsage * float64(w.CPUs)
			simulated[source] = scoreTotals(sourceEntry, sourceCPU-cpu, sourceMem-w.Mem, weights)
			simulated[target] = scoreTotals(targetEntry, targetCPU+cpu, targetMem+w.Mem, weights)
			after := CalculateImbalance(simulated)

			// Written so that a NaN gain (+Inf imbalance on both sides, from absurd
			// weights) is refused too.
			gain := before - after
			if !(gain >= minImprovement) || (ok && gain < best.ExpectedImprovement+minImprovement) {
				continue
			}

			move := Recommendation{
				VMID:                w.VMID,
				VMType:              w.Type,
				SourceNode:          source,
				TargetNode:          target,
				ScoreBefore:         before,
				ScoreAfter:          after,
				ExpectedImprovement: gain,
			}
			// After the gain, as a rule check searches every node's guests.
			if allowed, reason := checkMigration(move, workloads, rules); !allowed {
				logger.Debug("DRS planner: migration blocked by rule",
					"vmid", w.VMID, "source", source, "target", target, "reason", reason)
				continue
			}
			best, index, ok = move, j, true
		}
		simulated[source], simulated[target] = scores[source], scores[target]
	}

	if !ok {
		logger.Debug("DRS planner: no allowed move lowers the imbalance", "imbalance", fmt.Sprintf("%.4f", before))
		return best, index, false
	}
	logger.Debug("DRS planner: best move",
		"vmid", best.VMID, "source", best.SourceNode, "target", best.TargetNode,
		"before", fmt.Sprintf("%.4f", best.ScoreBefore), "after", fmt.Sprintf("%.4f", best.ScoreAfter))
	return best, index, true
}

// collapseHops merges the multiple migration hops the greedy loop can emit for a
// single guest in one run (e.g. a→b in one iteration, then b→c in a later one)
// into a single source→target recommendation. Recommendations are computed
// against each guest's real current location, so the intermediate node is a
// simulation artifact only — executing the net move reaches the same final
// placement with one live migration instead of two. A guest that nets back to
// its origin node is dropped entirely. First-appearance order is preserved.
func collapseHops(recs []Recommendation) []Recommendation {
	if len(recs) <= 1 {
		return recs
	}

	order := make([]int, 0, len(recs))
	merged := make(map[int]Recommendation, len(recs))
	for _, r := range recs {
		existing, ok := merged[r.VMID]
		if !ok {
			order = append(order, r.VMID)
			merged[r.VMID] = r
			continue
		}
		// Extend the net move: keep the original source and the first hop's
		// score-before, adopt the latest hop's target and score-after.
		existing.TargetNode = r.TargetNode
		existing.ScoreAfter = r.ScoreAfter
		existing.ExpectedImprovement = existing.ScoreBefore - r.ScoreAfter
		existing.Reason = fmt.Sprintf(
			"rebalance: consolidate %s %d to a single migration %s -> %s",
			existing.VMType, existing.VMID, existing.SourceNode, r.TargetNode,
		)
		merged[r.VMID] = existing
	}

	out := make([]Recommendation, 0, len(order))
	for _, vmid := range order {
		r := merged[vmid]
		if r.SourceNode == r.TargetNode {
			continue // net no-op: guest returned to its origin node
		}
		out = append(out, r)
	}
	return out
}

// findSourceTargetPairs returns candidate source→target pairs ordered by priority.
// Pairs are all combinations where source score > target score, ordered by
// score difference (largest gap first). bestMove weighs every pair, so the order
// only settles which of two equally good moves is taken.
func findSourceTargetPairs(scores map[string]NodeScore) [][2]string {
	if len(scores) < 2 {
		return nil
	}

	type nodeEntry struct {
		name  string
		score float64
	}
	sorted := make([]nodeEntry, 0, len(scores))
	for name, s := range scores {
		sorted = append(sorted, nodeEntry{name, s.Score})
	}

	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].score > sorted[j].score
	})

	// Generate all pairs where source has a higher score than target.
	type scoredPair struct {
		pair [2]string
		diff float64
	}
	var candidates []scoredPair
	for i := 0; i < len(sorted); i++ {
		for j := i + 1; j < len(sorted); j++ {
			if sorted[i].score <= sorted[j].score {
				continue
			}
			candidates = append(candidates, scoredPair{
				pair: [2]string{sorted[i].name, sorted[j].name},
				diff: sorted[i].score - sorted[j].score,
			})
		}
	}

	// Sort by score difference descending (biggest gap first).
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].diff > candidates[j].diff
	})

	pairs := make([][2]string, len(candidates))
	for i, c := range candidates {
		pairs[i] = c.pair
	}
	return pairs
}

func estimateWorkloadImpact(w Workload, weights Weights) float64 {
	var impact float64
	if w.CPUs > 0 {
		impact += weights.CPU * w.CPUUsage
	}
	if w.MaxMem > 0 {
		impact += weights.Memory * (float64(w.Mem) / float64(w.MaxMem))
	}
	return impact
}
