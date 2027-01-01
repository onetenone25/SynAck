package group

import (
	"math"
	"sort"
	"time"
)

const (
	// LinkStateTTL expires stale link states if a peer vanishes without notice.
	LinkStateTTL = 35 * time.Second
)

// LinkState is the compact neighbor table gossipped by each online member.
type LinkState struct {
	DeviceID    string           `json:"device_id"`
	Seq         uint64           `json:"seq"`
	Neighbors   map[string]int64 `json:"neighbors"` // neighbor DeviceID -> RTT ms
	Caps        NodeCapabilities `json:"caps"`
	ListenAddrs []string         `json:"listen_addrs,omitempty"`
	UpdatedAt   int64            `json:"updated_at"` // local receive/update unix ms
}

// Clone returns a deep copy of LinkState.
func (ls *LinkState) Clone() *LinkState {
	if ls == nil {
		return nil
	}
	cp := *ls
	cp.Neighbors = make(map[string]int64, len(ls.Neighbors))
	for k, v := range ls.Neighbors {
		cp.Neighbors[k] = v
	}
	cp.ListenAddrs = append([]string(nil), ls.ListenAddrs...)
	return &cp
}

// ElectHubs deterministically selects 0, 1, or 2 Hub nodes from the current
// online member set without any central coordinator:
//   - N <= 2: 0 hubs (standby or 1-to-1 direct mode)
//   - 3 <= N <= 5: 1 hub
//   - N >= 6: up to 2 hubs for load distribution and fast failover
func ElectHubs(online map[string]NodeCapabilities) []string {
	n := len(online)
	if n < 3 {
		return nil
	}
	type cand struct {
		id    string
		score int
	}
	cands := make([]cand, 0, n)
	for id, caps := range online {
		cands = append(cands, cand{id: id, score: caps.HubScore()})
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		return cands[i].id < cands[j].id
	})
	hubCount := 1
	if n >= 6 {
		hubCount = 2
	}
	out := make([]string, 0, hubCount)
	for i := 0; i < hubCount && i < len(cands); i++ {
		out = append(out, cands[i].id)
	}
	return out
}

// DesiredTopology describes the sparse Hub-and-Ring edges for selfID.
type DesiredTopology struct {
	Mode             string   // "standby" | "direct_1v1" | "ring" | "hub_and_ring"
	HubIDs           []string // Deterministically elected hub(s)
	RingNeighbors    []string // Left & right ring neighbors (0, 1, or 2 peers)
	DesiredNeighbors []string // Deduplicated union of ring + hub shortcut neighbors
}

// ComputeDesiredTopology computes the exact sparse Hub+Ring neighbor set for selfID.
//   - N <= 1: standby (0 neighbors)
//   - N == 2: direct_1v1 (1 neighbor, zero hub overhead)
//   - N == 3: ring triangle (2 neighbors = full reachability + 2-hop reroute)
//   - N >= 4: ring (left + right) + hub shortcut (O(N) total edges, <= 2 hops via hub,
//             full reverse-ring resilience if any edge or hub fails)
func ComputeDesiredTopology(selfID string, online map[string]NodeCapabilities) DesiredTopology {
	if len(online) <= 1 {
		return DesiredTopology{Mode: "standby"}
	}
	ids := make([]string, 0, len(online))
	foundSelf := false
	for id := range online {
		ids = append(ids, id)
		if id == selfID {
			foundSelf = true
		}
	}
	if !foundSelf {
		ids = append(ids, selfID)
	}
	sort.Strings(ids)
	n := len(ids)

	selfIdx := -1
	for i, id := range ids {
		if id == selfID {
			selfIdx = i
			break
		}
	}
	if n == 2 {
		other := ids[1-selfIdx]
		return DesiredTopology{
			Mode:             "direct_1v1",
			RingNeighbors:    []string{other},
			DesiredNeighbors: []string{other},
		}
	}

	hubs := ElectHubs(online)
	left := ids[(selfIdx-1+n)%n]
	right := ids[(selfIdx+1)%n]

	ringSet := make([]string, 0, 2)
	ringSet = append(ringSet, left)
	if right != left {
		ringSet = append(ringSet, right)
	}

	desiredMap := make(map[string]struct{}, 4)
	for _, r := range ringSet {
		desiredMap[r] = struct{}{}
	}

	isSelfHub := false
	for _, h := range hubs {
		if h == selfID {
			isSelfHub = true
		}
	}

	if isSelfHub {
		// Hub accepts spokes from all peers and maintains ring edges + peer hub shortcut.
		for _, h := range hubs {
			if h != selfID {
				desiredMap[h] = struct{}{}
			}
		}
		// Non-hubs connect to primary hub; when self is primary hub, we also allow
		// keeping edges to all online non-hubs (dialed symmetrically by lower ID).
		if len(hubs) > 0 && hubs[0] == selfID {
			for _, id := range ids {
				if id != selfID {
					desiredMap[id] = struct{}{}
				}
			}
		}
	} else if len(hubs) > 0 {
		// Non-hub node connects to left ring, right ring, and primary hub (max 3 links!).
		desiredMap[hubs[0]] = struct{}{}
	}

	desired := make([]string, 0, len(desiredMap))
	for id := range desiredMap {
		desired = append(desired, id)
	}
	sort.Strings(desired)

	mode := "hub_and_ring"
	if n == 3 {
		mode = "ring"
	}
	return DesiredTopology{
		Mode:             mode,
		HubIDs:           hubs,
		RingNeighbors:    ringSet,
		DesiredNeighbors: desired,
	}
}

// ComputeShortestPath runs Dijkstra on the current LinkState graph to find the
// lowest-cost multi-hop path from src to dst.
// Intermediate relay nodes with AllowRelay=false or non-desktop caps receive a
// cost penalty so traffic prefers desktop hubs and only uses mobile phones as a
// last-resort ring fallback.
func ComputeShortestPath(states map[string]*LinkState, src, dst string) ([]string, int64, bool) {
	if src == dst {
		return []string{src}, 0, true
	}
	if _, ok := states[src]; !ok {
		return nil, 0, false
	}

	// Build symmetric adjacency map where an edge (u,v) is active if u reports v
	// AND (either v has not published a fresher state dropping u, or v also reports u).
	adj := buildActiveAdjacency(states)
	if len(adj[src]) == 0 {
		return nil, 0, false
	}

	dist := make(map[string]int64, len(adj))
	rttSum := make(map[string]int64, len(adj))
	prev := make(map[string]string, len(adj))
	visited := make(map[string]bool, len(adj))

	for node := range adj {
		dist[node] = math.MaxInt64
	}
	dist[src] = 0
	rttSum[src] = 0

	for {
		u := ""
		best := int64(math.MaxInt64)
		for node, d := range dist {
			if !visited[node] && d < best {
				best = d
				u = node
			}
		}
		if u == "" || u == dst {
			break
		}
		visited[u] = true

		for v, edgeRTT := range adj[u] {
			if visited[v] {
				continue
			}
			if edgeRTT < 1 {
				edgeRTT = 1
			}
			hopCost := edgeRTT + 50
			// Apply relay suitability penalty ONLY to intermediate hops (not src or dst).
			if u != src {
				if ls, ok := states[u]; ok {
					if !ls.Caps.AllowRelay {
						hopCost += 500
					}
					if !ls.Caps.IsDesktop {
						hopCost += 150
					}
				}
			}
			alt := dist[u] + hopCost
			if alt < dist[v] || (alt == dist[v] && u < prev[v]) {
				dist[v] = alt
				rttSum[v] = rttSum[u] + edgeRTT
				prev[v] = u
			}
		}
	}

	if dist[dst] == math.MaxInt64 {
		return nil, 0, false
	}

	var rev []string
	for cur := dst; cur != ""; cur = prev[cur] {
		rev = append(rev, cur)
		if cur == src {
			break
		}
	}
	if len(rev) == 0 || rev[len(rev)-1] != src {
		return nil, 0, false
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev, rttSum[dst], true
}

func buildActiveAdjacency(states map[string]*LinkState) map[string]map[string]int64 {
	adj := make(map[string]map[string]int64, len(states))
	ensure := func(id string) {
		if _, ok := adj[id]; !ok {
			adj[id] = make(map[string]int64)
		}
	}
	for u, lsU := range states {
		if lsU == nil {
			continue
		}
		ensure(u)
		for v, rtt := range lsU.Neighbors {
			// Require mutual agreement when v's link state is known so a broken
			// link reported by either side is immediately purged from routing.
			if lsV, ok := states[v]; ok && lsV != nil {
				if _, back := lsV.Neighbors[u]; !back {
					continue
				}
			}
			ensure(v)
			if prev, exists := adj[u][v]; !exists || rtt < prev {
				adj[u][v] = rtt
				adj[v][u] = rtt
			}
		}
	}
	return adj
}
