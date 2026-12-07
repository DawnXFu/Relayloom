package shared

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// defaultMaxRunes matches the historical outbound display limit.
const defaultMaxRunes = 120

// NameOptions describes one target-native naming namespace.
//
// Only characters the target itself cannot carry belong here: a parser-
// delimited target such as Mihomo removes commas and colons, while a JSON
// target keeps them. Control characters are always removed because a
// multi-line subscription is line-oriented.
type NameOptions struct {
	// Forbidden carries runes replaced with a space before whitespace
	// collapsing.
	Forbidden string
	// MaxRunes caps the readable part. Zero uses defaultMaxRunes.
	MaxRunes int
	// MaxBytes additionally caps the encoded UTF-8 length when non-zero.
	MaxBytes int
	// Reserved names, compared case-insensitively, must not be assigned.
	Reserved []string
	// ReservedFn marks a prefix space the target generates itself, such as
	// Mihomo's inline dns-keyword-<n> providers.
	ReservedFn func(string) bool
	// AlwaysSuffix appends an identity marker to every name, even when the
	// readable base is unique. Targets that persist state under the emitted
	// name, such as sing-box's rule-set cache, need this so a name reused by a
	// different object can never expose another object's cached bytes.
	AlwaysSuffix bool
	// Suffix derives the identity marker from Key. Nil uses shortKey; cache-key
	// targets should use IdentitySuffix so distinct identities cannot collapse
	// to one marker.
	Suffix func(string) string
}

// NameRequest asks for one display name. Key is the workspace stable identity
// used to look the result up; Raw carries the user's original name.
type NameRequest struct {
	Key      string
	Raw      string
	Fallback string
}

// AllocateNames assigns one unique, readable name per request.
//
// Allocation is independent of request order: candidates are grouped by their
// sanitized name and every member of a collision group receives a short suffix
// derived from its stable key. Output order is never changed; callers keep the
// order that defines matching semantics.
func AllocateNames(requests []NameRequest, options NameOptions) map[string]string {
	type candidate struct {
		request NameRequest
		base    string
	}
	seen := make(map[string]bool, len(requests))
	candidates := make([]candidate, 0, len(requests))
	for _, request := range requests {
		if request.Key == "" || seen[request.Key] {
			continue
		}
		seen[request.Key] = true
		base := sanitizeName(request.Raw, options)
		if base == "" {
			base = sanitizeName(request.Fallback, options)
		}
		if base == "" {
			base = "name-" + shortKey(request.Key)
		}
		candidates = append(candidates, candidate{request: request, base: base})
	}
	// A stable processing order keeps residual uniqueness loops deterministic
	// even when the caller's order changes.
	sort.Slice(candidates, func(i, j int) bool {
		left, right := strings.ToLower(candidates[i].base), strings.ToLower(candidates[j].base)
		if left != right {
			return left < right
		}
		return candidates[i].request.Key < candidates[j].request.Key
	})
	counts := make(map[string]int, len(candidates))
	for _, item := range candidates {
		counts[strings.ToLower(item.base)]++
	}
	reserved := make(map[string]bool, len(options.Reserved))
	for _, name := range options.Reserved {
		reserved[strings.ToLower(name)] = true
	}
	isReserved := func(name string) bool {
		return reserved[strings.ToLower(name)] || options.ReservedFn != nil && options.ReservedFn(name)
	}
	used := make(map[string]bool, len(candidates))
	names := make(map[string]string, len(candidates))
	for _, item := range candidates {
		name := item.base
		if counts[strings.ToLower(item.base)] > 1 || options.AlwaysSuffix || isReserved(item.base) {
			name = suffixedName(item.base, item.request.Key, 1, options)
		}
		for n := 2; used[strings.ToLower(name)] || isReserved(name); n++ {
			name = suffixedName(item.base, item.request.Key, n, options)
		}
		used[strings.ToLower(name)] = true
		names[item.request.Key] = name
	}
	return names
}

func sanitizeName(raw string, options NameOptions) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(options.Forbidden, r) {
			return ' '
		}
		return r
	}, raw)
	collapsed := strings.Join(strings.Fields(cleaned), " ")
	return truncateName(collapsed, maxRunes(options), options.MaxBytes)
}

// suffixedName appends a short stable-key suffix, keeping the whole value
// inside the target's limits. The ordinal only appears when two stable keys
// shrink to the same short token.
func suffixedName(base, key string, ordinal int, options NameOptions) string {
	marker := shortKey(key)
	if options.Suffix != nil {
		marker = options.Suffix(key)
	}
	suffix := " (" + marker + ")"
	if ordinal > 1 {
		suffix += "-" + strconv.Itoa(ordinal)
	}
	return fitBase(base, suffix, options)
}

func fitBase(base, suffix string, options NameOptions) string {
	runes := []rune(base)
	maxRunes := maxRunes(options)
	for len(runes) > 0 {
		trimmed := string(runes)
		if len(runes)+len([]rune(suffix)) <= maxRunes &&
			(options.MaxBytes == 0 || len(trimmed)+len(suffix) <= options.MaxBytes) {
			return strings.TrimSpace(trimmed) + suffix
		}
		runes = runes[:len(runes)-1]
	}
	return suffix
}

func truncateName(value string, maxRunes, maxBytes int) string {
	runes := []rune(value)
	if len(runes) > maxRunes {
		runes = runes[:maxRunes]
	}
	for len(runes) > 0 && maxBytes > 0 && len(string(runes)) > maxBytes {
		runes = runes[:len(runes)-1]
	}
	return strings.TrimSpace(string(runes))
}

func maxRunes(options NameOptions) int {
	if options.MaxRunes > 0 {
		return options.MaxRunes
	}
	return defaultMaxRunes
}

// IdentitySuffix returns a stable marker for a workspace identity that is
// always a digest. shortKey keeps readable identifiers readable, which means
// two identities that differ only in punctuation can collapse to one token;
// identities used as cache keys cannot accept that.
func IdentitySuffix(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])[:8]
}

// shortKey derives a compact, stable suffix from a workspace identity. Readable
// identifiers keep a readable token; opaque identities use a short digest.
func shortKey(key string) string {
	if index := strings.LastIndexByte(key, '/'); index >= 0 {
		key = key[index+1:]
	}
	var readable strings.Builder
	for _, r := range key {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' {
			readable.WriteRune(r)
		}
	}
	if token := readable.String(); len(token) >= 2 && len(token) <= 12 {
		return token
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])[:8]
}
