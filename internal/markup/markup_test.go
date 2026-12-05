package markup

import (
	"strings"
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

func TestToHTMLConvertsOnlyListsOfTaskItems(t *testing.T) {
	got, err := ToHTML("- plain\n- [x] parent\n  - [ ] child\n")
	if err != nil {
		t.Fatal(err)
	}
	// TipTap's taskList holds task items only, so the outer, mixed list
	// stays a plain list; the nested list is all tasks and converts.
	if strings.Count(got, `data-type="taskList"`) != 1 || !strings.HasPrefix(got, "<ul>\n<li>plain</li>") {
		t.Errorf("got\n%s", got)
	}
	if !strings.Contains(got, `<li data-type="taskItem" data-checked="false"><p>child</p></li>`) {
		t.Errorf("nested task list not converted:\n%s", got)
	}
}

func TestToHTMLKeepsAngleBracketText(t *testing.T) {
	got, err := ToHTML("Return Vec<String> from parse; use <br> here.\n\n<details>\n")
	if err != nil {
		t.Fatal(err)
	}
	want := "<p>Return Vec&lt;String&gt; from parse; use &lt;br&gt; here.</p>\n<p>&lt;details&gt;</p>"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	// Read back, the text comes out as entities, which convert to the
	// same HTML again.
	md, err := ToMarkdown(got)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := ToHTML(md); err != nil || again != got {
		t.Errorf("re-reading changed the HTML\nmarkdown: %q\nhtml: %s", md, again)
	}
}

func TestToHTMLBlankIsPlanesEmptyValue(t *testing.T) {
	for _, in := range []string{"", "  \n"} {
		if got, err := ToHTML(in); err != nil || got != "<p></p>" {
			t.Errorf("ToHTML(%q) = %q, %v", in, got, err)
		}
	}
	if got, err := ToMarkdown("<p></p>"); err != nil || got != "" {
		t.Errorf("ToMarkdown(<p></p>) = %q, %v", got, err)
	}
}

func TestToMarkdownReadsTipTapTaskItems(t *testing.T) {
	cases := map[string]struct{ in, want string }{
		// The shape Plane's editor saves after a person edits a task list.
		"saved by the editor": {
			`<ul data-type="taskList">` +
				`<li data-checked="true" data-type="taskItem"><label><input type="checkbox" checked="checked"><span></span></label><div><p>done</p></div></li>` +
				`<li data-checked="false" data-type="taskItem"><label><input type="checkbox"><span></span></label><div><p>open</p></div></li>` +
				`</ul>`,
			"- [x] done\n- [ ] open",
		},
		"whitespace around the paragraph": {
			`<ul data-type="taskList"><li data-type="taskItem" data-checked="true">` +
				`<label><input type="checkbox" checked><span></span></label><div>` + "\n<p>done</p>\n" + `</div></li></ul>`,
			"- [x] done",
		},
		"a task list next to a plain list": {
			`<ul data-type="taskList"><li data-type="taskItem" data-checked="true"><p>a</p></li></ul><ul><li><p>b</p></li></ul>`,
			"- [x] a\n\n- b",
		},
		"empty paragraph before code block": {
			`<ul data-type="taskList"><li data-type="taskItem" data-checked="true"><div><p></p><pre><code class="language-go">x := 1</code></pre></div></li></ul>`,
			"- [x]\n  \n  ```go\n  x := 1\n  ```",
		},
		"inline emphasis without paragraph": {
			`<ul data-type="taskList"><li data-type="taskItem" data-checked="false"><strong>bold</strong></li></ul>`,
			"- [ ] **bold**",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := ToMarkdown(tc.in)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
}

func TestToHTMLEmptyTaskItemHoldsAParagraph(t *testing.T) {
	got, err := ToHTML("- [ ]\n- [x] done\n")
	if err != nil {
		t.Fatal(err)
	}
	if want := `<li data-type="taskItem" data-checked="false"><p></p></li>`; !strings.Contains(got, want) {
		t.Errorf("got\n%s\nwant it to contain\n%s", got, want)
	}
}

func TestToHTMLKeepsAComponentTagSpanningLines(t *testing.T) {
	got, err := ToHTML("ping <mention-component\n  entity_identifier=\"u1\"></mention-component> please")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "&lt;") || !strings.HasSuffix(got, `entity_identifier="u1"></mention-component> please</p>`) {
		t.Errorf("got\n%s", got)
	}
	// Block components spanning lines stay bare; inline mentions on their
	// own line stay inside <p>.
	block, err := ToHTML("<image-component\n  src=\"a\">\n</image-component>\n\n<mention-component\n  entity_identifier=\"u1\">\n</mention-component>")
	if err != nil {
		t.Fatal(err)
	}
	wantBlock := "<image-component\nsrc=\"a\">\n</image-component>\n<p><mention-component\nentity_identifier=\"u1\">\n</mention-component></p>"
	if block != wantBlock {
		t.Errorf("got\n%s\nwant\n%s", block, wantBlock)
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
	if want := "| a | b |\n|---|---|\n| 1 | 2 |"; got != want {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}

func TestComponentsSurviveARoundTrip(t *testing.T) {
	mention := `<mention-component entity_identifier="u1" entity_name="user_mention"></mention-component>`
	image := `<image-component src="asset-1" width="35%"></image-component>`
	in := "<p>ping " + mention + " please</p>" + image
	md, err := ToMarkdown(in)
	if err != nil {
		t.Fatal(err)
	}
	back, err := ToHTML(md)
	if err != nil {
		t.Fatal(err)
	}
	if want := "<p>ping " + mention + " please</p>\n" + image; back != want {
		t.Errorf("got\n%s\nwant\n%s\nmarkdown: %q", back, want, md)
	}
}

func TestRoundTrip(t *testing.T) {
	cases := map[string]string{
		"inline":                 "## Plan\n\nSome **bold**, *em*, `code` and ~~struck~~ text with a [link](https://example.com).",
		"task list":              "- [ ] step one\n- [x] step two",
		"mixed list":             "- plain\n- [x] task",
		"ordered list and quote": "1. first\n2. second\n\n> quoted",
		"table":                  "| a | b |\n|---|---|\n| 1 | 2 |",
		"code block":             "```go\nfmt.Println(\"hi\")\n```",
		"code span":              "Return `Vec<String>`.",
		"private-use characters": "a \ue0000\ue001 b",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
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
