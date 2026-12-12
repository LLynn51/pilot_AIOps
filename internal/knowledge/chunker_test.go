package knowledge

import (
	"github.com/rivo/uniseg"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestChunkTextPreservesGraphemesAndCoversWholeDocument(t *testing.T) {
	text := strings.Repeat("汉字e\u0301👨‍👩‍👧‍👦🇨🇳\r\n", 20)
	allowed := map[int]bool{0: true}
	g := uniseg.NewGraphemes(text)
	count := 0
	for g.Next() {
		count += len(g.Runes())
		allowed[count] = true
	}
	chunks, err := ChunkText(text, 32, 8)
	if err != nil {
		t.Fatal(err)
	}
	runes := []rune(text)
	last := 0
	for _, chunk := range chunks {
		if !allowed[chunk.StartRune] || !allowed[chunk.EndRune] || !utf8.ValidString(chunk.Content) || len([]rune(chunk.Content)) > 32 || chunk.StartRune > last || string(runes[chunk.StartRune:chunk.EndRune]) != chunk.Content {
			t.Fatalf("invalid chunk %+v", chunk)
		}
		last = chunk.EndRune
	}
	if last != len(runes) {
		t.Fatal("tail dropped")
	}
	if _, err = ChunkText("a"+strings.Repeat("\u0301", 100), 32, 0); err == nil {
		t.Fatal("oversized grapheme silently accepted")
	}
}
