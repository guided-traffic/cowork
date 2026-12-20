// Package richtext turns the Markdown a person or an agent wrote — a ticket's
// body, a comment, a question's options and answer — into the HTML another
// person's browser shows (docs/adr/0011 D6, docs/adr/0016 D7). It is not the
// canonical Markdown of a ticket, which internal/markdown writes; it reads
// what people wrote and makes it safe to show.
//
// Two steps, each enough on its own for what it guards. goldmark parses the
// text and renders HTML from the tree, after the tree is rewritten: raw HTML is
// shown as the text it is, never as markup; a link keeps only an http, https or
// mailto address or a relative one, opens in a new tab and carries
// rel="noopener noreferrer nofollow"; an image shows only when it names a
// raster attachment of the same ticket, and is then served from that
// attachment's own path — any other image becomes a link to its address, so
// nothing is fetched from elsewhere. bluemonday then holds the HTML to an
// allow-list of elements and attributes, the same rules again: whatever the
// first step let through by mistake, the second removes.
//
// What the parser reads is bounded (bounds.go): a text longer than the longest
// the API takes is not parsed at all but shown as written, escaped, in one
// preformatted block; below that, how deep blocks nest and how many emphasis,
// link and raw HTML markers are read as such are bounded per text.
package richtext

import (
	"bytes"
	"io"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/renderer"
	"github.com/yuin/goldmark/v2/renderer/html"
	"github.com/yuin/goldmark/v2/text"
	"github.com/yuin/goldmark/v2/util"
)

// Images are the raster attachments a text may show, by id, each with the
// path the backend delivers it at: the attachments of the text's own ticket
// whose type is shown inline (docs/adr/0016 D5, D7).
type Images map[uuid.UUID]string

// LinkRel is the rel every rendered link carries: no access to the page that
// opened it, no Referer, and no endorsement of the address.
const LinkRel = "noopener noreferrer nofollow"

// linkSchemes are the schemes a link may have; a link without one is
// relative to the installation.
var linkSchemes = map[string]bool{"http": true, "https": true, "mailto": true}

// attachmentContent is the path of an attachment's bytes, the only source an
// image may have; the id is what names the attachment, which then shows from
// the path Images gives it. The path is under the team family, or under the
// family before a tenant was called a team, which the texts written before
// name for good (docs/adr/0005 D1, docs/adr/0016 D7).
var attachmentContent = regexp.MustCompile(
	`^/api/v1/(?:teams|tenants)/[^/]+/projects/[^/]+/tickets/[0-9]+/attachments/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})/content$`)

var (
	// markdown is goldmark's parser with the bounds of bounds.go in place of
	// its CommonMark parsers, the tables of GitHub Flavored Markdown and its
	// bare addresses as links; the strikethrough is among the bounded
	// inline parsers.
	markdown = parser.New(
		parser.WithDefaultParsers(false),
		parser.WithBlockParsers(blockParsers()...),
		parser.WithInlineParsers(inlineParsers()...),
		parser.WithParagraphTransformers(paragraphTransformers()...),
		parser.WithExtensions(extension.NewTableParser(), extension.NewLinkifyParser()),
	)
	// renderHTML renders the tree. Tables carry their alignment as an
	// attribute, not a style, which the sanitiser and the browser's own
	// sanitiser keep. Raw HTML is shown as text: the renderer's default drops
	// it, and with it every word between angle brackets, Vec<String> included.
	renderHTML = html.New(
		html.WithExtensions(
			extension.NewTableHTMLRenderer(extension.WithTableCellAlignMethod(extension.TableCellAlignAttribute)),
			extension.NewStrikethroughHTMLRenderer(),
		),
		html.WithNodeRenderers(map[ast.NodeKind]html.NodeRenderer{
			ast.KindRawHTML:   html.NodeRendererFunc(renderRawInline),
			ast.KindHTMLBlock: html.NodeRendererFunc(renderRawBlock),
		}),
	)
	policy = newPolicy()
)

// HTML renders src as Markdown and sanitises the result. A text without
// visible content renders as the empty string, and a text longer than
// MaxLength as written, as plain text.
func HTML(src string, images Images) string {
	if utf8.RuneCountInString(src) > MaxLength {
		return plain(src)
	}
	source := []byte(src)
	doc := markdown.Parse(source)
	rewrite(doc, source, images)
	var out bytes.Buffer
	if err := renderHTML.Render(&out, source, doc); err != nil {
		// Rendering into memory does not fail; should it, nothing of the
		// text is shown rather than a part of it.
		return ""
	}
	return strings.TrimSpace(policy.Sanitize(out.String()))
}

// rewrite holds links and images to the rules of the package before anything
// is rendered.
func rewrite(doc ast.Node, source []byte, images Images) {
	var links, pictures []ast.Node
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n.Kind() {
		case ast.KindLink, ast.KindAutoLink:
			links = append(links, n)
		case ast.KindImage:
			pictures = append(pictures, n)
		}
		return ast.WalkContinue, nil
	})
	for _, n := range pictures {
		img := n.(*ast.Image)
		if path, ok := attachmentImage(img.Destination.Value(source), images); ok {
			img.Destination = text.NewSingleLineValueFromString(path, text.IdentityDecoder)
			continue
		}
		if insideLink(img) {
			// A link cannot hold another: the image's text stands in.
			unwrap(img)
			continue
		}
		// Not a raster attachment of this ticket: a link to the address,
		// which nothing loads unless a person follows it.
		link := ast.NewLink(img.Destination, ast.WithLinkTitle(img.Title))
		for c := img.FirstChild(); c != nil; {
			next := c.NextSibling()
			link.AppendChild(c)
			c = next
		}
		img.Parent().ReplaceChild(img, link)
		links = append(links, link)
	}
	for _, n := range links {
		destination := linkDestination(n, source)
		if !allowedLink(destination) {
			unwrap(n)
			continue
		}
		n.SetAttribute("rel", text.NewMultiLineValueFromString(LinkRel, text.IdentityDecoder))
		n.SetAttribute("target", text.NewMultiLineValueFromString("_blank", text.IdentityDecoder))
	}
}

// insideLink says whether a node is part of a link's text.
func insideLink(n ast.Node) bool {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if p.Kind() == ast.KindLink {
			return true
		}
	}
	return false
}

// linkDestination is the address a link or an autolink points to as the
// renderer writes it: decoded — its escapes and character references
// resolved — and then escaped as a URL. An e-mail autolink's address carries
// its mailto: already.
func linkDestination(n ast.Node, source []byte) string {
	if a, ok := n.(*ast.AutoLink); ok {
		return string(util.URLEscape([]byte(a.Destination.Value(source))))
	}
	return string(util.URLEscape([]byte(n.(*ast.Link).Destination.Value(source))))
}

// allowedLink says whether a link may point at the address: an http, https or
// mailto URL, or one relative to the installation.
func allowedLink(destination string) bool {
	u, err := url.Parse(strings.TrimSpace(destination))
	if err != nil {
		return false
	}
	return u.Scheme == "" || linkSchemes[strings.ToLower(u.Scheme)]
}

// attachmentImage is the path an image is shown from, when its address names a
// raster attachment of the ticket — by its path, on this installation's host
// or written with another — and false otherwise.
func attachmentImage(destination string, images Images) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(string(util.URLEscape([]byte(destination)))))
	if err != nil || (u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	m := attachmentContent.FindStringSubmatch(u.Path)
	if m == nil {
		return "", false
	}
	path, ok := images[uuid.MustParse(m[1])]
	return path, ok
}

// unwrap replaces a link or an image by what it shows: its text, or for an
// autolink the address as text.
func unwrap(n ast.Node) {
	parent := n.Parent()
	if a, ok := n.(*ast.AutoLink); ok {
		parent.ReplaceChild(n, ast.NewText(a.Label))
		return
	}
	for c := n.FirstChild(); c != nil; {
		next := c.NextSibling()
		parent.InsertBefore(n, c)
		c = next
	}
	parent.RemoveChild(n)
}

// renderRawInline renders inline raw HTML as the text it is.
func renderRawInline(w io.Writer, source []byte, n ast.Node, entering bool, _ renderer.Context) (ast.WalkStatus, error) {
	if entering {
		_, _ = w.Write(util.EscapeHTML(n.(*ast.RawHTML).Value.Bytes(source)))
	}
	return ast.WalkSkipChildren, nil
}

// renderRawBlock renders a block of raw HTML, its closing line included, as
// the text it is, in a paragraph.
func renderRawBlock(w io.Writer, source []byte, n ast.Node, entering bool, _ renderer.Context) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	raw := n.(*ast.HTMLBlock).Value.Bytes(source)
	_, _ = io.WriteString(w, "<p>")
	_, _ = w.Write(util.EscapeHTML(bytes.TrimRight(raw, "\r\n")))
	_, _ = io.WriteString(w, "</p>\n")
	return ast.WalkSkipChildren, nil
}

// newPolicy is the allow-list: the elements the Markdown above renders and
// nothing else, each with the attributes it needs. It is a subset of what
// Angular's own sanitiser keeps, so the browser removes nothing more.
func newPolicy() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	p.AllowElements("p", "br", "hr", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "ul", "ol", "li",
		"pre", "code", "em", "strong", "del", "table", "thead", "tbody", "tr", "th", "td")
	p.AllowAttrs("start").Matching(bluemonday.Integer).OnElements("ol")
	p.AllowAttrs("align").Matching(regexp.MustCompile(`^(left|center|right)$`)).OnElements("th", "td")

	p.AllowAttrs("href", "title").OnElements("a")
	p.AllowAttrs("rel").Matching(regexp.MustCompile(`^` + LinkRel + `$`)).OnElements("a")
	p.AllowAttrs("target").Matching(regexp.MustCompile(`^_blank$`)).OnElements("a")
	p.AllowURLSchemes("http", "https", "mailto")
	p.AllowRelativeURLs(true)
	p.RequireParseableURLs(true)
	p.RequireNoFollowOnLinks(true)
	p.RequireNoReferrerOnLinks(true)

	// An image only from the path of an attachment's bytes.
	p.AllowAttrs("src").Matching(attachmentContent).OnElements("img")
	p.AllowAttrs("alt", "title").OnElements("img")
	return p
}
