// Package search implements RecallVault's 3-way hybrid retrieval (FTS + 384d E5 + 768d SigLIP 2)
// with modality-normalized Reciprocal Rank Fusion (RRF).
package search

import "sort"

// DefaultRRFK is the standard Reciprocal Rank Fusion dampening constant (k = 60).
const DefaultRRFK = 60.0

// DefaultSemanticCorroboration controls the tie-breaking boost when BOTH text_vec and image_vec
// agree on a multimodal item without giving screenshots an unfair 2x additive budget over notes.
const DefaultSemanticCorroboration = 0.15

// MinImageCosineSim filters out pure-noise SigLIP 2 visual matches (unrelated images sit ~0.01-0.06,
// positive cross-modal matches sit ~0.10-0.17+).
const MinImageCosineSim = 0.08

// MaxImageCandidates caps the number of SigLIP 2 visual candidates contributed to RRF per query.
const MaxImageCandidates = 10

// RRFWeights configures channel contributions in Reciprocal Rank Fusion.
type RRFWeights struct {
	FTS   float64
	Text  float64
	Image float64
}

// DefaultRRFWeights balances exact bilingual lexical/OCR recall with E5 text semantics and
// SigLIP 2 cross-modal visual recall (verified via offline 40-query IR ablation in benchmarks/eval/).
var DefaultRRFWeights = RRFWeights{
	FTS:   1.2,
	Text:  1.0,
	Image: 0.85,
}

// RankedCandidate is an intermediate fused item ID with score and provenance tags.
type RankedCandidate struct {
	ItemID         string
	Score          float64
	MatchedSources []string
}

// FuseRRF merges ranked ID lists from FTS, 384-dim text vector, and 768-dim visual vector channels
// using Modality-Normalized Reciprocal Rank Fusion:
//
//	score(d) = rrf_fts(d) + max(rrf_text(d), rrf_img(d)) + alpha * min(rrf_text(d), rrf_img(d))
//
// Why modality-normalized instead of naive 3-way additive RRF?
// Text notes and webpages only have `text_vec` (`image_vec IS NULL`), while screenshots have BOTH
// `text_vec` and `image_vec`. Naive additive RRF grants every screenshot a second semantic budget,
// causing unrelated screenshots to leapfrog #1 text notes on pure-text queries (verified in
// benchmarks/eval/). Combining semantic channels with `max + alpha*min` eliminates sparse-modality
// presence bias while preserving strong visual recall and multimodal agreement boosts.
func FuseRRF(ftsIDs, textIDs, imageIDs []string, weights RRFWeights, k float64) []RankedCandidate {
	return fuseRRFInternal(ftsIDs, textIDs, imageIDs, weights, k, DefaultSemanticCorroboration)
}

// FuseNaiveAdditiveRRF implements uncalibrated additive 3-way RRF (retained for offline IR ablation).
func FuseNaiveAdditiveRRF(ftsIDs, textIDs, imageIDs []string, weights RRFWeights, k float64) []RankedCandidate {
	return fuseRRFInternal(ftsIDs, textIDs, imageIDs, weights, k, 1.0)
}

func fuseRRFInternal(
	ftsIDs, textIDs, imageIDs []string,
	weights RRFWeights,
	k float64,
	corroborationAlpha float64,
) []RankedCandidate {
	if k <= 0 {
		k = DefaultRRFK
	}
	type acc struct {
		ftsScore  float64
		textScore float64
		imgScore  float64
		sources   map[string]struct{}
	}
	scores := make(map[string]*acc, len(ftsIDs)+len(textIDs)+len(imageIDs))

	getOrCreate := func(id string) *acc {
		entry, ok := scores[id]
		if !ok {
			entry = &acc{sources: make(map[string]struct{}, 3)}
			scores[id] = entry
		}
		return entry
	}

	addChannel := func(ids []string, weight float64, sourceTag string, assign func(e *acc, v float64)) {
		if weight <= 0 {
			return
		}
		seen := make(map[string]struct{}, len(ids))
		rank := 0
		for _, id := range ids {
			if id == "" {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			rank++
			entry := getOrCreate(id)
			assign(entry, weight/(k+float64(rank)))
			entry.sources[sourceTag] = struct{}{}
		}
	}

	addChannel(ftsIDs, weights.FTS, "fts", func(e *acc, v float64) { e.ftsScore = v })
	addChannel(textIDs, weights.Text, "text_semantic", func(e *acc, v float64) { e.textScore = v })
	addChannel(imageIDs, weights.Image, "visual_semantic", func(e *acc, v float64) { e.imgScore = v })

	out := make([]RankedCandidate, 0, len(scores))
	for id, entry := range scores {
		hi, lo := entry.textScore, entry.imgScore
		if lo > hi {
			hi, lo = lo, hi
		}
		total := entry.ftsScore + hi + corroborationAlpha*lo

		srcs := make([]string, 0, len(entry.sources))
		for s := range entry.sources {
			srcs = append(srcs, s)
		}
		sort.Strings(srcs)
		out = append(out, RankedCandidate{
			ItemID:         id,
			Score:          total,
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
