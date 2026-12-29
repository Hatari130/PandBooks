package parser_test

import (
	"strings"
	"testing"

	"bookpress/internal/parser"
)

func TestStripRunningHeaderFooterAndLigatures(t *testing.T) {
	// Case 1: Space-separated bottom running chapter title + page number & broken ¤ ligatures
	page1 := "First of all, Bazin was never as preoccupied with the ¤lm issue\n\nThe Desire for Cinema 17"
	got1 := parser.StripRunningHeaderFooter(page1, "Cinephilia and History", "1 The Desire for Cinema", false)
	if strings.Contains(got1, "The Desire for Cinema") || strings.Contains(got1, "17") {
		t.Fatalf("failed to strip bottom running footer: %q", got1)
	}
	if !strings.Contains(got1, "film issue") {
		t.Fatalf("failed to fix broken ¤ ligature: %q", got1)
	}

	// Case 2: 2-line wrapped bottom running footer
	page2 := "Farber provides what is perhaps an extreme example.\nThe Cinephiliac Moment and Panoramic\nPerception 31"
	got2 := parser.StripRunningHeaderFooter(page2, "Cinephilia and History", "2 The Cinephiliac Moment and Panoramic Perception", false)
	if strings.Contains(got2, "Perception 31") || strings.Contains(got2, "Panoramic") {
		t.Fatalf("failed to strip 2-line wrapped footer: %q", got2)
	}

	// Case 3: Small-caps mixed-case leading page number running header
	page3 := "138 The AesTheTiCs And PoliTiCs of CinemATiC\nPedesTriAnism\nEye's preservation of the documentary is a consequence."
	got3 := parser.StripRunningHeaderFooter(page3, "The Aesthetics and Politics of Cinematic Pedestrianism", "4. Flaneur", false)
	if strings.Contains(got3, "138") || strings.Contains(got3, "PedesTriAnism") {
		t.Fatalf("failed to strip small-caps wrapped header: %q", got3)
	}
	if !strings.Contains(got3, "Eye's preservation") {
		t.Fatalf("accidentally stripped body prose: %q", got3)
	}

	// Case 4: Real prose sentence ending in period near bottom must NOT be stripped
	page4 := "First paragraph.\nIn the 1920s, cinema found 17 new ways to move."
	got4 := parser.StripRunningHeaderFooter(page4, "Book", "Chapter 1", false)
	if !strings.Contains(got4, "17 new ways to move.") {
		t.Fatalf("real prose sentence was falsely stripped: %q", got4)
	}
}
