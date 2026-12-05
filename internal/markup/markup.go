// Package markup converts between the Markdown people and agents write and
// the HTML Plane stores for descriptions and comments.
//
// Plane's editor is TipTap. Most Markdown maps onto plain HTML it reads, but
// task lists do not: TipTap reads only <ul data-type="taskList"> holding
// <li data-type="taskItem" data-checked="true|false"> whose content is
// paragraphs. Both directions translate that shape.
package markup

import (
	"bytes"
	"strings"

	"github.com/JohannesKaufmann/html-to-markdown/v2/converter"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/base"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/commonmark"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/strikethrough"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/table"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var md = goldmark.New(goldmark.WithExtensions(extension.GFM))

// ToHTML renders Markdown (GitHub flavor: tables, task lists,
// strikethrough, autolinks) as HTML Plane's editor reads. Raw HTML in the
// input is dropped, goldmark's safe default.
func ToHTML(markdown string) (string, error) {
	if strings.TrimSpace(markdown) == "" {
		return "", nil
	}
	var buf bytes.Buffer
	if err := md.Convert([]byte(markdown), &buf); err != nil {
		return "", err
	}
	nodes, err := parseFragment(buf.String())
	if err != nil {
		return "", err
	}
	buf.Reset()
	for _, n := range nodes {
		walk(n, toTipTapTaskList)
		if err := html.Render(&buf, n); err != nil {
			return "", err
		}
	}
	return strings.TrimSpace(buf.String()), nil
}

// ToMarkdown converts Plane's HTML to Markdown. Plane stores an empty
// description as "<p></p>", which becomes "".
func ToMarkdown(input string) (string, error) {
	if strings.TrimSpace(input) == "" {
		return "", nil
	}
	nodes, err := parseFragment(input)
	if err != nil {
		return "", err
	}
	doc := &html.Node{Type: html.DocumentNode}
	for _, n := range nodes {
		doc.AppendChild(n)
	}
	walk(doc, fromTipTapTaskItem)
	out, err := toMarkdown.ConvertNode(doc)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

var toMarkdown = func() *converter.Converter {
	conv := converter.NewConverter(converter.WithPlugins(
		base.NewBasePlugin(),
		commonmark.NewCommonmarkPlugin(),
		strikethrough.NewStrikethroughPlugin(),
		table.NewTablePlugin(table.WithHeaderPromotion(true)),
	))
	// A checkbox is a task list marker: "[x] " or "[ ] ". Writing it here
	// keeps the brackets from being escaped as text would be.
	conv.Register.RendererFor("input", converter.TagTypeInline, func(_ converter.Context, w converter.Writer, n *html.Node) converter.RenderStatus {
		if attr(n, "type") != "checkbox" {
			return converter.RenderTryNext
		}
		if hasAttr(n, "checked") {
			_, _ = w.WriteString("[x] ")
		} else {
			_, _ = w.WriteString("[ ] ")
		}
		return converter.RenderSuccess
	}, converter.PriorityEarly)
	return conv
}()

func parseFragment(s string) ([]*html.Node, error) {
	return html.ParseFragment(strings.NewReader(s), &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body})
}

// walk calls fn on n and its descendants, parents first. fn may change
// n's children.
func walk(n *html.Node, fn func(*html.Node)) {
	fn(n)
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		walk(c, fn)
		c = next
	}
}

// toTipTapTaskList turns a list of goldmark task items,
// <li><input type="checkbox" checked> text</li>, into TipTap's
// <ul data-type="taskList"> of
// <li data-type="taskItem" data-checked="true"><p>text</p></li>.
// A list mixing task and plain items stays as goldmark wrote it, because a
// TipTap taskList holds task items only.
func toTipTapTaskList(ul *html.Node) {
	if ul.DataAtom != atom.Ul {
		return
	}
	var items []*html.Node
	for c := ul.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode {
			continue
		}
		if c.DataAtom != atom.Li || taskCheckbox(c) == nil {
			return
		}
		items = append(items, c)
	}
	if len(items) == 0 {
		return
	}
	ul.Attr = append(ul.Attr, html.Attribute{Key: "data-type", Val: "taskList"})
	for _, li := range items {
		box := taskCheckbox(li)
		holder := box.Parent
		holder.RemoveChild(box)
		if t := holder.FirstChild; t != nil && t.Type == html.TextNode {
			t.Data = strings.TrimLeft(t.Data, " ")
		}
		wrapInlineRuns(li)
		li.Attr = []html.Attribute{
			{Key: "data-type", Val: "taskItem"},
			{Key: "data-checked", Val: boolString(hasAttr(box, "checked"))},
		}
	}
}

// taskCheckbox returns the checkbox goldmark puts first in a task item, or
// first in its first paragraph when the list is loose; nil if li is not a
// task item.
func taskCheckbox(li *html.Node) *html.Node {
	box := firstNonSpace(li)
	if box != nil && box.DataAtom == atom.P {
		box = firstNonSpace(box)
	}
	if box == nil || box.DataAtom != atom.Input || attr(box, "type") != "checkbox" {
		return nil
	}
	return box
}

func firstNonSpace(n *html.Node) *html.Node {
	c := n.FirstChild
	for c != nil && c.Type == html.TextNode && strings.TrimSpace(c.Data) == "" {
		c = c.NextSibling
	}
	return c
}

// wrapInlineRuns puts each run of inline children of n into a <p>, as a
// TipTap task item holds paragraphs, not bare text.
func wrapInlineRuns(n *html.Node) {
	var p *html.Node
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		if isBlock(c) {
			p = nil
		} else {
			if p == nil {
				if c.Type == html.TextNode && strings.TrimSpace(c.Data) == "" {
					n.RemoveChild(c)
					c = next
					continue
				}
				p = &html.Node{Type: html.ElementNode, Data: "p", DataAtom: atom.P}
				n.InsertBefore(p, c)
			}
			n.RemoveChild(c)
			p.AppendChild(c)
		}
		c = next
	}
	// Drop the trailing whitespace goldmark leaves before a nested list.
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.DataAtom == atom.P {
			if t := c.LastChild; t != nil && t.Type == html.TextNode {
				t.Data = strings.TrimRight(t.Data, " \n")
			}
		}
	}
}

func isBlock(n *html.Node) bool {
	switch n.DataAtom {
	case atom.P, atom.Ul, atom.Ol, atom.Pre, atom.Blockquote, atom.Div, atom.Table,
		atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.Hr:
		return true
	}
	return false
}

// fromTipTapTaskItem turns TipTap's task item, which the editor saves as
// <li data-type="taskItem" data-checked="true"><label><input ...></label>
// <div><p>text</p></div></li>, into <li><p><input checked> text</p></li>,
// which the converter writes as "- [x] text".
func fromTipTapTaskItem(li *html.Node) {
	if li.DataAtom != atom.Li || attr(li, "data-type") != "taskItem" {
		return
	}
	// TipTap reads data-checked="" as checked, like a boolean attribute.
	checked := hasAttr(li, "data-checked") && (attr(li, "data-checked") == "true" || attr(li, "data-checked") == "")
	for c := li.FirstChild; c != nil; {
		next := c.NextSibling
		switch c.DataAtom {
		case atom.Label, atom.Input:
			li.RemoveChild(c)
		case atom.Div:
			for gc := c.FirstChild; gc != nil; {
				gnext := gc.NextSibling
				c.RemoveChild(gc)
				li.InsertBefore(gc, c)
				gc = gnext
			}
			li.RemoveChild(c)
		}
		c = next
	}
	box := &html.Node{Type: html.ElementNode, Data: "input", DataAtom: atom.Input,
		Attr: []html.Attribute{{Key: "type", Val: "checkbox"}}}
	if checked {
		box.Attr = append(box.Attr, html.Attribute{Key: "checked"})
	}
	target := li
	if first := li.FirstChild; first != nil && first.DataAtom == atom.P {
		target = first
	}
	target.InsertBefore(box, target.FirstChild)
	li.Attr = nil
	if ul := li.Parent; ul != nil {
		ul.Attr = nil
	}
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func hasAttr(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Key == key {
			return true
		}
	}
	return false
}

func boolString(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
