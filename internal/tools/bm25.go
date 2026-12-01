package tools

import (
	"math"
	"strings"
)

// BM25 ranker (ported from Pi's extensions/tool-search/tool.ts).
// Replaces substring matching with real relevance ranking: term frequency
// saturates (k1), long documents are penalized (b), rare terms score higher
// (IDF). This is what makes tool discovery actually work for vague queries.

const (
	bm25k1 = 1.2
	bm25b  = 0.75
)

// tokenize lowercases and splits on non-alphanumerics.
func tokenize(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
}

// bm25Doc is one ranked document (a tool's name + description).
type bm25Doc struct {
	name   string
	tokens []string
	tf     map[string]int
	length int
}

// bm25Index holds the corpus statistics.
type bm25Index struct {
	docs    []bm25Doc
	docFreq map[string]int
	avgLen  float64
	n       int
}

func newBM25Index(names []string, text func(string) string) *bm25Index {
	idx := &bm25Index{docFreq: map[string]int{}}
	var totalLen int
	for _, name := range names {
		toks := tokenize(name + " " + text(name))
		tf := map[string]int{}
		seen := map[string]bool{}
		for _, t := range toks {
			tf[t]++
			if !seen[t] {
				seen[t] = true
				idx.docFreq[t]++
			}
		}
		idx.docs = append(idx.docs, bm25Doc{name: name, tokens: toks, tf: tf, length: len(toks)})
		totalLen += len(toks)
	}
	idx.n = len(idx.docs)
	if idx.n > 0 {
		idx.avgLen = float64(totalLen) / float64(idx.n)
	}
	return idx
}

// idf with smoothing so unseen terms don't explode.
func (idx *bm25Index) idf(term string) float64 {
	df := idx.docFreq[term]
	return math.Log(1 + (float64(idx.n)-float64(df)+0.5)/(float64(df)+0.5))
}

// score ranks one document against query terms.
func (idx *bm25Index) score(doc bm25Doc, terms []string) float64 {
	var s float64
	for _, t := range terms {
		tf := float64(doc.tf[t])
		if tf == 0 {
			continue
		}
		idf := idx.idf(t)
		denom := tf + bm25k1*(1-bm25b+bm25b*float64(doc.length)/idx.avgLen)
		s += idf * (tf * (bm25k1 + 1)) / denom
	}
	// Boost exact name matches — a query for "bash" should rank bash first.
	for _, t := range terms {
		if strings.Contains(strings.ToLower(doc.name), t) {
			s += 2.0
		}
	}
	return s
}

// rank returns tool names sorted by relevance, highest first.
func (idx *bm25Index) rank(query string) []string {
	terms := tokenize(query)
	// Synonym expansion for vague queries (e.g. "modify" -> "edit").
	terms = expandSynonyms(terms)
	type scored struct {
		name  string
		score float64
	}
	var out []scored
	for _, doc := range idx.docs {
		s := idx.score(doc, terms)
		if s > 0 {
			out = append(out, scored{doc.name, s})
		}
	}
	// Insertion sort is fine for a handful of tools.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].score > out[j-1].score; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	names := make([]string, len(out))
	for i, s := range out {
		names[i] = s.name
	}
	return names
}

// expandSynonyms adds related terms so vague queries still rank.
func expandSynonyms(terms []string) []string {
	syn := map[string][]string{
		"modify":   {"edit", "change"},
		"change":   {"edit", "modify"},
		"patch":    {"edit"},
		"create":   {"write", "make"},
		"make":     {"write", "create"},
		"run":      {"bash", "execute", "shell"},
		"execute":  {"bash", "run", "shell"},
		"shell":    {"bash", "command"},
		"command":  {"bash", "shell"},
		"terminal": {"bash", "shell"},
		"view":     {"read", "cat"},
		"cat":      {"read"},
		"search":   {"grep", "find"},
		"find":     {"grep", "glob", "search"},
		"list":     {"glob", "ls"},
		"delete":   {"bash", "remove"},
		"remove":   {"bash", "delete"},
	}
	seen := map[string]bool{}
	var out []string
	for _, t := range terms {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
		for _, s := range syn[t] {
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	return out
}
