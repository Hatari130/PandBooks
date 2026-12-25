package translator

import (
	"testing"

	"bookpress/internal/storage"
)

func TestExtractPartialSegments(t *testing.T) {
	raw := `<seg id="1">第一段已经译完。</seg>

<seg id="2">第二段正在流式输出中，还没闭合</se`
	got := extractPartialSegments(raw, 3)
	if got[0] != "第一段已经译完。" {
		t.Fatalf("seg 1 mismatch: %q", got[0])
	}
	if got[1] != "第二段正在流式输出中，还没闭合" {
		t.Fatalf("seg 2 mismatch: %q", got[1])
	}
	if got[2] != "" {
		t.Fatalf("seg 3 should be empty, got: %q", got[2])
	}

	// Ensure trailing <glossary> block never leaks into segment preview
	rawWithGloss := `<seg id="1">段落一。</seg>
<glossary>
- ジャン＝リュック・ゴダール → 让-吕克·戈达尔
1. ショット → 镜头
</glossary>`
	got2 := extractPartialSegments(rawWithGloss, 1)
	if got2[0] != "段落一。" {
		t.Fatalf("glossary leaked into seg preview: %q", got2[0])
	}
	terms := extractGlossaryBlock(rawWithGloss)
	if len(terms) != 2 {
		t.Fatalf("expected 2 glossary entries, got %d: %#v", len(terms), terms)
	}
	if terms[0].Source != "ジャン＝リュック・ゴダール" || terms[0].Target != "让-吕克·戈达尔" {
		t.Fatalf("term 0 mismatch: %#v", terms[0])
	}
	if terms[1].Source != "ショット" || terms[1].Target != "镜头" {
		t.Fatalf("term 1 mismatch: %#v", terms[1])
	}
}

func TestMergeGlossaryPreservesExistingAndDeduplicates(t *testing.T) {
	st := storage.NewStore(t.TempDir())
	book := &storage.BookProject{
		ID:        "bk_gloss_test",
		TitleOrig: "Test",
		Glossary: []storage.GlossaryEntry{
			{Source: "John Ford", Target: "约翰·福特"},
		},
	}
	if err := st.SaveBook(book); err != nil {
		t.Fatal(err)
	}

	merged, added, err := st.MergeGlossary(book.ID, []storage.GlossaryEntry{
		{Source: "john ford", Target: "错误覆写"},
		{Source: "Howard Hawks", Target: "霍华德·霍克斯"},
		{Source: "HOWARD HAWKS", Target: "重复项"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if added != 1 || len(merged) != 2 {
		t.Fatalf("expected added=1 total=2, got added=%d total=%d (%#v)", added, len(merged), merged)
	}
	if merged[0].Target != "约翰·福特" {
		t.Fatalf("existing locked entry was overwritten: %#v", merged[0])
	}
}
