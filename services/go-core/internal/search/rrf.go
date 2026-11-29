// Package search implements RecallVault's 3-way hybrid retrieval (FTS + 384d E5 + 768d SigLIP 2) with RRF fusion.
package search

import "sort"

// DefaultRRFK is the standard Reciprocal Rank Fusion dampening constant (k = 60).
const DefaultRRFK = 60.0

// RRFWeights configures channel contributions in Reciprocal Rank Fusion.
type RRFWeights struct {
	FTS   float64
	Text  float64
	Image float64
}

// DefaultRRFWeights balances exact bilingual keyword/OCR matches with semantic and visual recall.
var DefaultRRFWeights = RRFWeights{
	FTS:   1.2,
	Text:  1.0,
	Image: 0.9,
}

// RankedCandidate is an intermediate fused item ID with score and provenance tags.
type RankedCandidate struct {
	ItemID         string
	Score          float64
	MatchedSources []string
}

// FuseRRF merges ranked ID lists from FTS, 384-dim text vector, and 768-dim visual vector channels
// using Reciprocal Rank Fusion: score(d) = sum_r(w_r / (k + rank_r(d))).
//
// Because SigLIP 2 cosine similarities naturally sit in ~0.10-0.17 while E5 sits in ~0.80-0.88,
// rank-based RRF fuses both spaces without fragile score calibration or absolute cutoffs.
func FuseRRF(ftsIDs, textIDs, imageIDs []string, weights RRFWeights, k float64) []RankedCandidate {
	if k <= 0 {
		k = DefaultRRFK
	}
	type acc struct {
		score   float64
		sources map[string]struct{}
	}
	scores := make(map[string]*acc, len(ftsIDs)+len(textIDs)+len(imageIDs))

	addChannel := func(ids []string, weight float64, sourceTag string) {
		if weight <= 0 {
			return
		}
		seenInChannel := make(map[string]struct{}, len(ids))
		rank := 0
		for _, id := range ids {
			if id == "" {
				continue
			}
			if _, dup := seenInChannel[id]; dup {
				continue
			}
			seenInChannel[id] = struct{}{}
			rank++

			entry, ok := scores[id]
			if !ok {
				entry = &acc{sources: make(map[string]struct{}, 3)}
				scores[id] = entry
			}
			entry.score += weight / (k + float64(rank))
			entry.sources[sourceTag] = struct{}{}
		}
	}

	addChannel(ftsIDs, weights.FTS, "fts")
	addChannel(textIDs, weights.Text, "text_semantic")
	addChannel(imageIDs, weights.Image, "visual_semantic")

	out := make([]RankedCandidate, 0, len(scores))
	for id, entry := range scores {
		srcs := make([]string, 0, len(entry.sources))
		for s := range entry.sources {
			srcs = append(srcs, s)
		}
		sort.Strings(srcs)
		out = append(out, RankedCandidate{
			ItemID:         id,
			Score:          entry.score,
			MatchedSources: srcs,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Score == out[j].Score {
			return out[i].ItemID < out[j].ItemID
		}
		return out[i].Score > out[j].Score
	})
	return out
}
