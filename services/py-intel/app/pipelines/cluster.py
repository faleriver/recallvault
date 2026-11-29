"""Unsupervised HDBSCAN clustering over 384-dim text vectors using scikit-learn."""

from __future__ import annotations

import re
from collections import Counter
from dataclasses import dataclass

import numpy as np
from sklearn.cluster import HDBSCAN

from app.pipelines.embed import l2_normalize

_STOPWORDS = frozenset(
    {
        "the",
        "and",
        "for",
        "with",
        "from",
        "that",
        "this",
        "into",
        "your",
        "how",
        "why",
        "what",
        "when",
        "http",
        "https",
        "www",
        "com",
        "org",
        "net",
        "html",
        "screenshot",
        "image",
        "untitled",
    }
)
_TOKEN_RE = re.compile(r"[a-zA-Z][a-zA-Z0-9_+-]{1,24}|[\u4e00-\u9fff]{2,8}")


@dataclass(frozen=True)
class ClusterInputPoint:
    item_id: str
    vec: np.ndarray
    title_hint: str


@dataclass(frozen=True)
class ClusterResult:
    cluster_index: int
    suggested_label: str
    item_ids: list[str]
    centroid_vec: list[float]


def _suggest_label(titles: list[str], vectors: np.ndarray, centroid: np.ndarray) -> str:
    """Generate a concise bilingual topic label from cluster titles and centroid proximity."""
    counts: Counter[str] = Counter()
    for title in titles:
        for tok in _TOKEN_RE.findall(title):
            key = tok.lower() if tok.isascii() else tok
            if key not in _STOPWORDS:
                counts[key] += 1

    if counts:
        top_terms = [term for term, _ in counts.most_common(3)]
        label = " / ".join(top_terms)
        return label[:64]

    # Fallback: title of the item closest to the cluster centroid
    sims = vectors @ centroid
    best_idx = int(np.argmax(sims))
    best_title = titles[best_idx].strip() if best_idx < len(titles) else ""
    if best_title:
        return best_title[:64]
    return "Topic Cluster"


def recluster_vectors(
    points: list[ClusterInputPoint],
    min_cluster_size: int = 3,
) -> list[ClusterResult]:
    """Run HDBSCAN over L2-normalized text vectors and compute normalized centroids."""
    effective_min_size = max(2, min_cluster_size)
    if len(points) < effective_min_size:
        return []

    matrix = np.stack([p.vec.astype(np.float32, copy=False) for p in points], axis=0)
    matrix = l2_normalize(matrix)

    # Euclidean distance on unit-normalized vectors is strictly monotonic with cosine distance.
    clusterer = HDBSCAN(
        min_cluster_size=effective_min_size,
        min_samples=max(1, min(effective_min_size, 2)),
        metric="euclidean",
        copy=True,
    )
    labels = clusterer.fit_predict(matrix)

    grouped: dict[int, list[int]] = {}
    for idx, label in enumerate(labels):
        label_int = int(label)
        if label_int < 0:  # HDBSCAN noise (-1)
            continue
        grouped.setdefault(label_int, []).append(idx)

    results: list[ClusterResult] = []
    for cluster_idx in sorted(grouped.keys()):
        member_indices = grouped[cluster_idx]
        member_vecs = matrix[member_indices]
        centroid = l2_normalize(member_vecs.mean(axis=0, keepdims=True))[0]
        member_titles = [points[i].title_hint for i in member_indices]
        label = _suggest_label(member_titles, member_vecs, centroid)
        results.append(
            ClusterResult(
                cluster_index=cluster_idx,
                suggested_label=label,
                item_ids=[points[i].item_id for i in member_indices],
                centroid_vec=centroid.tolist(),
            )
        )

    return results
