package workflow_test

import (
	"testing"

	"github.com/hugoschool/area/backend/workflow"
)

func TestParseTemplate(t *testing.T) {
	refs, err := workflow.ParseTemplate("hello {{ trigger.subject }} and {{ node_2.file_id }}")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 {
		t.Fatalf("expected 2 refs, got %d", len(refs))
	}
	if refs[0].Root != "trigger" || len(refs[0].Path) != 1 || refs[0].Path[0] != "subject" {
		t.Fatalf("unexpected first ref: %+v", refs[0])
	}
	if refs[1].Root != "node_2" || refs[1].Path[0] != "file_id" {
		t.Fatalf("unexpected second ref: %+v", refs[1])
	}
}

func TestParseTemplateRejectsCode(t *testing.T) {
	if _, err := workflow.ParseTemplate("{{ trigger.subject + 1 }}"); err == nil {
		t.Fatal("expected invalid template")
	}
}

func TestRenderTemplateMissingIsEmpty(t *testing.T) {
	data := map[string]map[string]any{
		"trigger": {"body": map[string]any{"subject": "hello"}},
	}
	rendered, err := workflow.RenderTemplate(data, "subject={{ trigger.body.subject }} missing={{ trigger.body.nope }}")
	if err != nil {
		t.Fatal(err)
	}
	if rendered != "subject=hello missing=" {
		t.Fatalf("unexpected render %q", rendered)
	}
}

func TestLookupPathNestedAndIndexed(t *testing.T) {
	data := map[string]map[string]any{
		"node_2": {
			"items": []any{
				map[string]any{"name": "first"},
				map[string]any{"name": "second"},
			},
		},
	}
	value, found := workflow.LookupPath(data, "node_2", []string{"items", "1", "name"})
	if !found || value != "second" {
		t.Fatalf("unexpected lookup %v %v", value, found)
	}
	if _, found := workflow.LookupPath(data, "node_2", []string{"items", "9"}); found {
		t.Fatal("expected missing index")
	}
}
