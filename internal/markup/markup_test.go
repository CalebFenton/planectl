package markup

import (
	"testing"
)

func TestToHTMLTaskListsUseTipTapShape(t *testing.T) {
	cases := map[string]string{
		"tight": "- [ ] open\n- [x] done **bold**\n",
		"loose": "- [ ] open\n\n- [x] done **bold**\n",
	}
	want := `<ul data-type="taskList">` + "\n" +
		`<li data-type="taskItem" data-checked="false"><p>open</p></li>` + "\n" +
		`<li data-type="taskItem" data-checked="true"><p>done <strong>bold</strong></p></li>` + "\n" +
		`</ul>`
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := ToHTML(in)
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("got\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func TestToHTMLKeepsPlainListsAndNestedTaskLists(t *testing.T) {
	got, err := ToHTML("- plain\n- [x] parent\n  - [ ] child\n")
	if err != nil {
		t.Fatal(err)
	}
	// A list mixing plain and task items stays as goldmark wrote it:
	// TipTap's taskList holds task items only. The nested all-task list
	// converts.
	want := "<ul>\n<li>plain</li>\n" +
		`<li><input checked="" disabled="" type="checkbox"/> parent` + "\n" +
		`<ul data-type="taskList">` + "\n" +
		`<li data-type="taskItem" data-checked="false"><p>child</p></li>` + "\n</ul>\n</li>\n</ul>"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestToMarkdownReadsTipTapTaskItems(t *testing.T) {
	// The shape Plane's editor saves after a person edits a task list.
	in := `<ul data-type="taskList">` +
		`<li data-checked="true" data-type="taskItem"><label><input type="checkbox" checked="checked"><span></span></label><div><p>done</p></div></li>` +
		`<li data-checked="false" data-type="taskItem"><label><input type="checkbox"><span></span></label><div><p>open [link](x)</p></div></li>` +
		`</ul>`
	got, err := ToMarkdown(in)
	if err != nil {
		t.Fatal(err)
	}
	want := "- [x] done\n- [ ] open \\[link](x)"
	if got != want {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}

func TestToMarkdownReadsTipTapTables(t *testing.T) {
	// Plane's editor saves header cells in <tbody> and paragraphs in cells.
	in := `<table><tbody>` +
		`<tr><th colspan="1" rowspan="1"><p>a</p></th><th colspan="1" rowspan="1"><p>b</p></th></tr>` +
		`<tr><td colspan="1" rowspan="1"><p>1</p></td><td colspan="1" rowspan="1"><p>2</p></td></tr>` +
		`</tbody></table>`
	got, err := ToMarkdown(in)
	if err != nil {
		t.Fatal(err)
	}
	want := "| a | b |\n|---|---|\n| 1 | 2 |"
	if got != want {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}

func TestRoundTrip(t *testing.T) {
	cases := []string{
		"## Plan\n\nSome **bold**, *em*, `code` and ~~struck~~ text with a [link](https://example.com).",
		"- [ ] step one\n- [x] step two",
		"1. first\n2. second\n\n> quoted",
		"| a | b |\n|---|---|\n| 1 | 2 |",
		"```go\nfmt.Println(\"hi\")\n```",
	}
	for _, in := range cases {
		t.Run(in, func(t *testing.T) {
			h, err := ToHTML(in)
			if err != nil {
				t.Fatal(err)
			}
			// Plane wraps saved HTML in a <div>.
			got, err := ToMarkdown("<div>" + h + "</div>")
			if err != nil {
				t.Fatal(err)
			}
			if got != in {
				t.Errorf("round trip changed the Markdown\nin:   %q\nhtml: %s\nout:  %q", in, h, got)
			}
		})
	}
}

func TestEmpty(t *testing.T) {
	for _, in := range []string{"", "  \n"} {
		if got, err := ToHTML(in); err != nil || got != "" {
			t.Errorf("ToHTML(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "<p></p>"} {
		if got, err := ToMarkdown(in); err != nil || got != "" {
			t.Errorf("ToMarkdown(%q) = %q, %v", in, got, err)
		}
	}
}
