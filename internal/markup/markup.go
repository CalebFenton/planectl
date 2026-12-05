// Package markup converts between the Markdown people and agents write and
// the HTML Plane stores for descriptions and comments.
//
// Plane's editor is TipTap, which reads most Markdown output as is. This
// package translates what it does not, in both directions:
//   - Task lists: TipTap reads only <ul data-type="taskList"> holding
//     <li data-type="taskItem" data-checked="true|false"> whose content is
//     paragraphs.
//   - Mentions, images and embeds are custom elements such as
//     <mention-component>. They stay raw HTML in the Markdown, so a
//     description read, edited and written back keeps them.
package markup

import (
	"bytes"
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
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	ghtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// emptyHTML is how Plane stores an empty description; it rejects "".
const emptyHTML = "<p></p>"

// componentTag matches an opening or closing tag of one of Plane's editor
// components.
var componentTag = regexp.MustCompile(`^</?[a-z][a-z0-9]*(?:-[a-z0-9]+)*-component(?:[\s/>]|$)`)

// inlineComponent is the one component that sits inside a paragraph; the
// others (images, embeds) are blocks.
const inlineComponent = "mention-component"

func isComponent(n *xhtml.Node) bool {
	return n.Type == xhtml.ElementNode && strings.HasSuffix(n.Data, "-component")
}

// ToHTML renders Markdown (GitHub flavor) as HTML Plane's editor reads.
// Blank Markdown gives Plane's empty value, which also clears a
// description.
func ToHTML(markdown string) (string, error) {
	if strings.TrimSpace(markdown) == "" {
		return emptyHTML, nil
	}
	var buf bytes.Buffer
	if err := toHTML.Convert([]byte(markdown), &buf); err != nil {
		return "", err
	}
	return strings.TrimSpace(buf.String()), nil
}

var toHTML = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithParserOptions(parser.WithASTTransformers(util.Prioritized(taskLists{}, 100))),
	// goldmark's own HTML renderer registers at 1000; 100 takes precedence.
	goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(planeRenderer{}, 100))),
)

// taskLists turns lists of goldmark task items into TipTap task lists.
type taskLists struct{}

func (taskLists) Transform(doc *ast.Document, _ text.Reader, _ parser.Context) {
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if list, ok := n.(*ast.List); ok && entering {
			toTaskList(list)
		}
		return ast.WalkContinue, nil
	})
}

// toTaskList converts list when every item starts with a checkbox. A list
// mixing task and plain items stays a plain list, because a TipTap
// taskList holds task items only.
func toTaskList(list *ast.List) {
	if list.IsOrdered() || !list.HasChildren() {
		return
	}
	var boxes []*east.TaskCheckBox
	for li := list.FirstChild(); li != nil; li = li.NextSibling() {
		first := li.FirstChild()
		if first == nil {
			return
		}
		// goldmark puts the checkbox first in the item's text block, or in
		// its first paragraph when the list is loose.
		box, ok := first.FirstChild().(*east.TaskCheckBox)
		if !ok {
			return
		}
		boxes = append(boxes, box)
	}
	list.SetAttributeString("data-type", "taskList")
	li := list.FirstChild()
	for _, box := range boxes {
		box.Parent().RemoveChild(box.Parent(), box)
		li.SetAttributeString("data-type", "taskItem")
		li.SetAttributeString("data-checked", strconv.FormatBool(box.IsChecked))
		for c := li.FirstChild(); c != nil; c = c.NextSibling() {
			if tb, ok := c.(*ast.TextBlock); ok {
				p := ast.NewParagraph()
				for t := tb.FirstChild(); t != nil; t = tb.FirstChild() {
					p.AppendChild(p, t)
				}
				li.ReplaceChild(li, tb, p)
				c = p
			}
		}
		li = li.NextSibling()
	}
}

func isTaskItem(n ast.Node) bool {
	if n == nil || n.Kind() != ast.KindListItem {
		return false
	}
	v, _ := n.AttributeString("data-type")
	return v == "taskItem"
}

// planeRenderer writes task items as <li ...><p>…</p></li>, the shape
// TipTap saves, and handles raw HTML: Plane's component tags pass through,
// and any other raw HTML is written as text, so "Vec<String>" survives
// instead of being dropped. Plane sanitizes stored HTML itself.
type planeRenderer struct{}

func (planeRenderer) RegisterFuncs(r renderer.NodeRendererFuncRegisterer) {
	r.Register(ast.KindListItem, func(w util.BufWriter, _ []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			_, _ = w.WriteString("</li>\n")
			return ast.WalkContinue, nil
		}
		_, _ = w.WriteString("<li")
		if n.Attributes() != nil {
			ghtml.RenderAttributes(w, n, ghtml.ListItemAttributeFilter)
		}
		_ = w.WriteByte('>')
		if _, ok := n.FirstChild().(*ast.TextBlock); !ok && n.FirstChild() != nil && !isTaskItem(n) {
			_ = w.WriteByte('\n')
		}
		return ast.WalkContinue, nil
	})
	r.Register(ast.KindParagraph, func(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		if holdsOnlyBlockComponent(n, src) {
			// Markdown has no raw HTML block for a line holding an open and
			// a close tag, so goldmark parses the component as a
			// paragraph; Plane stores it bare.
			if !entering {
				_ = w.WriteByte('\n')
			}
			return ast.WalkContinue, nil
		}
		switch {
		case entering:
			_, _ = w.WriteString("<p>")
		case isTaskItem(n.Parent()):
			_, _ = w.WriteString("</p>")
		default:
			_, _ = w.WriteString("</p>\n")
		}
		return ast.WalkContinue, nil
	})
	r.Register(ast.KindRawHTML, func(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			tag := n.(*ast.RawHTML).Segments.Value(src)
			if componentTag.Match(tag) {
				_, _ = w.Write(tag)
			} else {
				_, _ = w.Write(util.EscapeHTML(tag))
			}
		}
		return ast.WalkSkipChildren, nil
	})
	r.Register(ast.KindHTMLBlock, func(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		b := n.(*ast.HTMLBlock)
		block := b.Lines().Value(src)
		if b.HasClosure() {
			block = append(block, b.ClosureLine.Value(src)...)
		}
		trimmed := bytes.TrimLeft(block, " ")
		if isBlockComponent(trimmed) {
			_, _ = w.Write(block)
			return ast.WalkContinue, nil
		}
		body := bytes.TrimRight(block, "\r\n")
		if !componentTag.Match(trimmed) {
			body = util.EscapeHTML(body)
		}
		_, _ = w.WriteString("<p>")
		_, _ = w.Write(body)
		_, _ = w.WriteString("</p>\n")
		return ast.WalkContinue, nil
	})
}

func isBlockComponent(tag []byte) bool {
	return componentTag.Match(tag) &&
		!bytes.HasPrefix(tag, []byte("<"+inlineComponent)) &&
		!bytes.HasPrefix(tag, []byte("</"+inlineComponent))
}

func holdsOnlyBlockComponent(p ast.Node, src []byte) bool {
	var first, last []byte
	for c := p.FirstChild(); c != nil; c = c.NextSibling() {
		if t, ok := c.(*ast.Text); ok && t.Segment.Len() == 0 {
			continue
		}
		raw, ok := c.(*ast.RawHTML)
		if !ok || !isBlockComponent(raw.Segments.Value(src)) {
			return false
		}
		if first == nil {
			first = raw.Segments.Value(src)
		}
		last = raw.Segments.Value(src)
	}
	return first != nil && !bytes.HasPrefix(first, []byte("</")) &&
		(bytes.HasPrefix(last, []byte("</")) || bytes.HasSuffix(bytes.TrimSpace(last), []byte("/>")))
}

// ToMarkdown converts Plane's HTML to Markdown. Plane's empty value
// becomes "".
func ToMarkdown(input string) (string, error) {
	out, err := toMarkdown.ConvertString(input)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

const componentsKey = "plane-components"

var toMarkdown = func() *converter.Converter {
	conv := converter.NewConverter(converter.WithPlugins(
		base.NewBasePlugin(),
		// The list end comment separates adjacent lists with
		// <!--THE END-->, which ToHTML would write back as text.
		commonmark.NewCommonmarkPlugin(commonmark.WithListEndComment(false)),
		strikethrough.NewStrikethroughPlugin(),
		// TipTap saves table header cells in <tbody>, with no <thead>.
		table.NewTablePlugin(table.WithHeaderPromotion(true)),
	))

	// The converter collapses the whitespace around an element it does not
	// know, so each component is swapped for a stub it knows (<wbr> inline,
	// <div> block) before that collapse, at PriorityLate, and the component
	// is written in the stub's place.
	conv.Register.PreRenderer(func(ctx converter.Context, doc *xhtml.Node) {
		stubs := map[*xhtml.Node]*xhtml.Node{}
		var stash func(*xhtml.Node)
		stash = func(n *xhtml.Node) {
			if isComponent(n) {
				stub := &xhtml.Node{Type: xhtml.ElementNode, Data: "div", DataAtom: atom.Div}
				if n.Data == inlineComponent {
					stub.Data, stub.DataAtom = "wbr", atom.Wbr
				}
				stubs[stub] = n
				n.Parent.InsertBefore(stub, n)
				n.Parent.RemoveChild(n)
				return
			}
			for c := n.FirstChild; c != nil; {
				next := c.NextSibling
				stash(c)
				c = next
			}
		}
		stash(doc)
		converter.SetState(ctx, componentsKey, stubs)
	}, converter.PriorityLate-1)

	conv.Register.Renderer(func(ctx converter.Context, w converter.Writer, n *xhtml.Node) converter.RenderStatus {
		component, ok := converter.GetState[map[*xhtml.Node]*xhtml.Node](ctx, componentsKey)[n]
		if !ok {
			return converter.RenderTryNext
		}
		block := component.Data != inlineComponent
		if block {
			_, _ = w.WriteString("\n\n")
		}
		_ = xhtml.Render(w, component)
		if block {
			_, _ = w.WriteString("\n\n")
		}
		return converter.RenderSuccess
	}, converter.PriorityEarly)

	// TipTap saves a task item as
	// <li data-type="taskItem" data-checked="true"><label><input ...></label><div><p>text</p></div></li>.
	conv.Register.RendererFor("li", converter.TagTypeBlock, func(ctx converter.Context, w converter.Writer, n *xhtml.Node) converter.RenderStatus {
		if v, _ := attr(n, "data-type"); v != "taskItem" {
			return converter.RenderTryNext
		}
		stubs := converter.GetState[map[*xhtml.Node]*xhtml.Node](ctx, componentsKey)
		var content bytes.Buffer
		var first *xhtml.Node
		var render func(*xhtml.Node)
		render = func(parent *xhtml.Node) {
			for c := range parent.ChildNodes() {
				switch {
				case c.DataAtom == atom.Label || c.DataAtom == atom.Input:
				case c.DataAtom == atom.Div && stubs[c] == nil:
					_, _ = content.WriteString("\n\n")
					render(c)
					_, _ = content.WriteString("\n\n")
				default:
					before := content.Len()
					ctx.RenderNodes(ctx, &content, c)
					if first == nil && len(bytes.TrimSpace(content.Bytes()[before:])) > 0 {
						first = c
					}
				}
			}
		}
		render(n)
		// TipTap reads data-checked="" as checked, like a boolean attribute.
		if v, ok := attr(n, "data-checked"); ok && (v == "true" || v == "") {
			_, _ = w.WriteString("[x]")
		} else {
			_, _ = w.WriteString("[ ]")
		}
		if body := bytes.TrimSpace(content.Bytes()); len(body) > 0 {
			// A block other than a paragraph cannot share the task marker's line.
			switch first.DataAtom {
			case atom.Div, atom.Pre, atom.Ul, atom.Ol, atom.Blockquote, atom.Table, atom.Hr,
				atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
				_, _ = w.WriteString("\n\n")
			default:
				_ = w.WriteByte(' ')
			}
			_, _ = w.Write(body)
		}
		return converter.RenderSuccess
	}, converter.PriorityEarly)

	// The base plugin removes <input>. Task items of a list goldmark left
	// plain keep theirs; written here, the marker's brackets are not
	// escaped as text.
	conv.Register.RendererFor("input", converter.TagTypeInline, func(_ converter.Context, w converter.Writer, n *xhtml.Node) converter.RenderStatus {
		if v, _ := attr(n, "type"); v != "checkbox" {
			return converter.RenderTryNext
		}
		if _, ok := attr(n, "checked"); ok {
			_, _ = w.WriteString("[x]")
		} else {
			_, _ = w.WriteString("[ ]")
		}
		if next := n.NextSibling; next == nil || next.Type != xhtml.TextNode || !strings.HasPrefix(next.Data, " ") {
			_ = w.WriteByte(' ')
		}
		return converter.RenderSuccess
	}, converter.PriorityEarly)

	return conv
}()

func attr(n *xhtml.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}
