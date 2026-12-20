package tests

import (
	"testing"

	"github.com/specgate/specgate/services/verifier/internal/engine"
)

func TestDiffUsesHunkLineNumbers(t *testing.T) {
	raw := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -10,2 +20,3 @@\n context\n-old\n+new\n+second\n"
	diff, err := engine.ParseUnifiedDiff(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(diff.AddedLines) != 2 || diff.AddedLines[0].Line != 21 || diff.AddedLines[1].Line != 22 {
		t.Fatalf("wrong added line numbers: %+v", diff.AddedLines)
	}
}

func TestDeletedFileAndAddedMetadataLikeLine(t *testing.T) {
	raw := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ /dev/null\n@@ -1 +0,0 @@\n-old\n"
	diff, err := engine.ParseUnifiedDiff(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(diff.DeletedFiles) != 1 || diff.DeletedFiles[0] != "a.go" {
		t.Fatalf("deleted file missing: %+v", diff)
	}
	raw = "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -0,0 +1 @@\n+++ b/looks-like-a-header\n"
	diff, err = engine.ParseUnifiedDiff(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(diff.AddedLines) != 1 || diff.AddedLines[0].Text != "++ b/looks-like-a-header" || diff.AddedLines[0].File != "a.go" {
		t.Fatalf("added line parsed as header: %+v", diff)
	}
}
