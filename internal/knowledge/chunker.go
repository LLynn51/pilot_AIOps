package knowledge

import (
	"fmt"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

type TextChunk struct {
	Content            string
	StartRune, EndRune int
}

// ChunkText splits only at UAX #29 grapheme boundaries and retains at most overlap runes.
// A single over-budget grapheme is rejected instead of silently exceeding the embedding budget.
func ChunkText(text string, size, overlap int) ([]TextChunk, error) {
	if size <= 0 || overlap < 0 || overlap >= size || !utf8.ValidString(text) {
		return nil, fmt.Errorf("invalid chunk input")
	}
	type boundary struct{ byteOffset, runeOffset int }
	boundaries := []boundary{{0, 0}}
	g := uniseg.NewGraphemes(text)
	runes := 0
	for g.Next() {
		start, end := g.Positions()
		count := utf8.RuneCountInString(text[start:end])
		if count > size {
			return nil, fmt.Errorf("grapheme exceeds chunk budget")
		}
		runes += count
		boundaries = append(boundaries, boundary{end, runes})
	}
	result := make([]TextChunk, 0)
	for start := 0; start < len(boundaries)-1; {
		end := start + 1
		for end+1 < len(boundaries) && boundaries[end+1].runeOffset-boundaries[start].runeOffset <= size {
			end++
		}
		result = append(result, TextChunk{Content: text[boundaries[start].byteOffset:boundaries[end].byteOffset], StartRune: boundaries[start].runeOffset, EndRune: boundaries[end].runeOffset})
		if end == len(boundaries)-1 {
			break
		}
		next := end
		for next-1 > start && boundaries[end].runeOffset-boundaries[next-1].runeOffset <= overlap {
			next--
		}
		start = next
	}
	return result, nil
}
