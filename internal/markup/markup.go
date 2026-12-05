// Package markup converts between the Markdown people and agents write and
// the HTML Plane stores for descriptions and comments.
//
// Plane's editor is TipTap, which reads most Markdown output as is, with
// two exceptions this package translates in both directions:
//   - Task lists: TipTap reads only <ul data-type="taskList"> holding
//     <li data-type="taskItem" data-checked="true|false"> whose content is
//     paragraphs.
//   - Mentions, images and embeds are custom elements such as
//     <mention-component>. They stay raw HTML in the Markdown, so a
//     description read, edited and written back keeps them.
package markup

import (
	"bytes"
	"html"
	"regexp"
	"strconv"
	"strings"

	"github.com/JohannesKaufmann/html-to-markdown/v2/converter"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/base"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/commonmark"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/strikethrough"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/table"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/util"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// emptyHTML is how Plane stores an empty description; it rejects "".
const emptyHTML = "<p></p>"

// componentTag matches a raw HTML tag of one of Plane's editor components.
var componentTag = regexp.MustCompile(`^</?[a-z]+(-[a-z]+)*-component\b`)

// inlineComponent is the one component that sits inside a paragraph; the
// others (images, embeds) are blocks.
const inlineComponent = "mention-component"

func isComponent(n *xhtml.Node) bool {
	return n.Type == xhtml.ElementNode && strings.HasSuffix(n.Data, "-component")
}

// unwrapBlockComponent replaces a paragraph holding nothing but a block
// component with the component, as Plane stores it. Markdown has no raw
// HTML block for a line holding an open and a close tag, so goldmark puts
// such a line in a paragraph.
func unwrapBlockComponent(p *xhtml.Node) {
	if p.DataAtom != atom.P {
		return
	}
	c := firstNonSpace(p)
	if c == nil || !isComponent(c) || c.Data == inlineComponent {
		return
	}
	for rest := c.NextSibling; rest != nil; rest = rest.NextSibling {
		if rest.Type != xhtml.TextNode || strings.TrimSpace(rest.Data) != "" {
			return
		}
	}
	p.RemoveChild(c)
	p.Parent.InsertBefore(c, p)
	p.Parent.RemoveChild(p)
}

var md = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(rawHTMLRenderer{}, 100))),
)

// rawHTMLRenderer passes Plane's component tags through and writes any
// other raw HTML as text, so "Vec<String>" survives instead of being
// dropped. Plane sanitizes stored HTML itself.
type rawHTMLRenderer struct{}

func (rawHTMLRenderer) RegisterFuncs(r renderer.NodeRendererFuncRegisterer) {
	r.Register(ast.KindRawHTML, func(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			segs := n.(*ast.RawHTML).Segments
			for i := range segs.Len() {
				seg := segs.At(i)
				writeRaw(w, seg.Value(src))
			}
		}
		return ast.WalkSkipChildren, nil
	})
	r.Register(ast.KindHTMLBlock, func(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		b := n.(*ast.HTMLBlock)
		var text bytes.Buffer
		for i := range b.Lines().Len() {
			line := b.Lines().At(i)
			text.Write(line.Value(src))
		}
		if b.HasClosure() {
			text.Write(b.ClosureLine.Value(src))
		}
		if componentTag.Match(text.Bytes()) {
			_, _ = w.Write(text.Bytes())
		} else {
			_, _ = w.WriteString("<p>" + html.EscapeString(strings.TrimRight(text.String(), "\n")) + "</p>\n")
		}
		return ast.WalkContinue, nil
	})
}

func writeRaw(w util.BufWriter, tag []byte) {
	if componentTag.Match(tag) {
		_, _ = w.Write(tag)
	} else {
		_, _ = w.WriteString(html.EscapeString(string(tag)))
	}
}

// ToHTML renders Markdown (GitHub flavor: tables, task lists,
// strikethrough, autolinks) as HTML Plane's editor reads. Blank Markdown
// gives Plane's empty value, which also clears a description.
func ToHTML(markdown string) (string, error) {
	if strings.TrimSpace(markdown) == "" {
		return emptyHTML, nil
	}
	var buf bytes.Buffer
	if err := md.Convert([]byte(markdown), &buf); err != nil {
		return "", err
	}
	body := &xhtml.Node{Type: xhtml.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := xhtml.ParseFragment(&buf, body)
	if err != nil {
		return "", err
	}
	for _, n := range nodes {
		body.AppendChild(n)
	}
	walk(body, func(n *xhtml.Node) {
		toTipTapTaskList(n)
		unwrapBlockComponent(n)
	})
	var out bytes.Buffer
	for n := range body.ChildNodes() {
		if err := xhtml.Render(&out, n); err != nil {
			return "", err
		}
	}
	return strings.TrimSpace(out.String()), nil
}

// ToMarkdown converts Plane's HTML to Markdown. Plane's empty value
// becomes "".
func ToMarkdown(input string) (string, error) {
	body := &xhtml.Node{Type: xhtml.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := xhtml.ParseFragment(strings.NewReader(input), body)
	if err != nil {
		return "", err
	}
	for _, n := range nodes {
		body.AppendChild(n)
	}
	// The converter collapses the whitespace around an element it does not
	// know, so each component goes through it as a placeholder and comes
	// back as raw HTML afterwards.
	var components []string
	var walkErr error
	walk(body, func(n *xhtml.Node) {
		fromTipTapTaskItem(n)
		if !isComponent(n) || walkErr != nil {
			return
		}
		var raw strings.Builder
		walkErr = xhtml.Render(&raw, n)
		placeholder := &xhtml.Node{Type: xhtml.TextNode, Data: placeholder(len(components))}
		components = append(components, raw.String())
		if n.Data != inlineComponent {
			p := &xhtml.Node{Type: xhtml.ElementNode, Data: "p", DataAtom: atom.P}
			p.AppendChild(placeholder)
			placeholder = p
		}
		n.Parent.InsertBefore(placeholder, n)
		n.Parent.RemoveChild(n)
	})
	if walkErr != nil {
		return "", walkErr
	}
	doc := &xhtml.Node{Type: xhtml.DocumentNode}
	doc.AppendChild(body)
	out, err := toMarkdown.ConvertNode(doc)
	if err != nil {
		return "", err
	}
	md := string(out)
	for i, raw := range components {
		md = strings.Replace(md, placeholder(i), raw, 1)
	}
	return strings.TrimSpace(md), nil
}

// placeholder is text the converter passes through unchanged: Unicode
// private-use characters around a number.
func placeholder(i int) string { return "\uE000" + strconv.Itoa(i) + "\uE001" }

var toMarkdown = func() *converter.Converter {
	conv := converter.NewConverter(converter.WithPlugins(
		base.NewBasePlugin(),
		commonmark.NewCommonmarkPlugin(),
		strikethrough.NewStrikethroughPlugin(),
		table.NewTablePlugin(table.WithHeaderPromotion(true)),
	))
	// Written here, the task marker's brackets are not escaped as text.
	conv.Register.RendererFor("input", converter.TagTypeInline, func(_ converter.Context, w converter.Writer, n *xhtml.Node) converter.RenderStatus {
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

// walk calls fn on n and its descendants, parents first. fn may change
// n's children.
func walk(n *xhtml.Node, fn func(*xhtml.Node)) {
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
func toTipTapTaskList(ul *xhtml.Node) {
	if ul.DataAtom != atom.Ul {
		return
	}
	var items []*xhtml.Node
	for c := ul.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != xhtml.ElementNode {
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
	ul.Attr = append(ul.Attr, xhtml.Attribute{Key: "data-type", Val: "taskList"})
	for _, li := range items {
		box := taskCheckbox(li)
		holder := box.Parent
		holder.RemoveChild(box)
		if t := holder.FirstChild; t != nil && t.Type == xhtml.TextNode {
			t.Data = strings.TrimLeft(t.Data, " ")
		}
		wrapInlineRuns(li)
		li.Attr = []xhtml.Attribute{
			{Key: "data-type", Val: "taskItem"},
			{Key: "data-checked", Val: strconv.FormatBool(hasAttr(box, "checked"))},
		}
	}
}

// taskCheckbox returns the checkbox goldmark puts first in a task item, or
// first in its first paragraph when the list is loose; nil if li is not a
// task item.
func taskCheckbox(li *xhtml.Node) *xhtml.Node {
	box := firstNonSpace(li)
	if box != nil && box.DataAtom == atom.P {
		box = firstNonSpace(box)
	}
	if box == nil || box.DataAtom != atom.Input || attr(box, "type") != "checkbox" {
		return nil
	}
	return box
}

func firstNonSpace(n *xhtml.Node) *xhtml.Node {
	c := n.FirstChild
	for c != nil && c.Type == xhtml.TextNode && strings.TrimSpace(c.Data) == "" {
		c = c.NextSibling
	}
	return c
}

// wrapInlineRuns puts each run of inline children of n into a <p>, as a
// TipTap task item holds paragraphs, not bare text.
func wrapInlineRuns(n *xhtml.Node) {
	var p *xhtml.Node
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		switch {
		case isBlock(c):
			p = nil
		case p == nil && c.Type == xhtml.TextNode && strings.TrimSpace(c.Data) == "":
			n.RemoveChild(c)
		default:
			if p == nil {
				p = &xhtml.Node{Type: xhtml.ElementNode, Data: "p", DataAtom: atom.P}
				n.InsertBefore(p, c)
			}
			n.RemoveChild(c)
			p.AppendChild(c)
		}
		c = next
	}
	// Drop the newline goldmark leaves before a nested list.
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if t := c.LastChild; c.DataAtom == atom.P && t != nil && t.Type == xhtml.TextNode {
			t.Data = strings.TrimRight(t.Data, " \n")
		}
	}
}

func isBlock(n *xhtml.Node) bool {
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
func fromTipTapTaskItem(li *xhtml.Node) {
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
	box := &xhtml.Node{
		Type: xhtml.ElementNode, Data: "input", DataAtom: atom.Input,
		Attr: []xhtml.Attribute{{Key: "type", Val: "checkbox"}},
	}
	if checked {
		box.Attr = append(box.Attr, xhtml.Attribute{Key: "checked"})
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

func attr(n *xhtml.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func hasAttr(n *xhtml.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Key == key {
			return true
		}
	}
	return false
}
