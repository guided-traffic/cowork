# Rendered Markdown

How the Markdown people and agents write — a ticket's body, a comment, a question's options and its
answer — becomes the HTML the browser shows: the package that renders and sanitises it, the routes
and fields that answer it, and the components that show it. The decisions are [ADR 0011] D6 (rendered
Markdown is sanitised on the server) and [ADR 0016] D7 (an image only of the ticket's own raster
attachments); the security perspective — what it defends against and what it leaves open — is
[docs/security/rendered-markdown.md](../security/rendered-markdown.md). Read against the tree on
2026-10-07.

It is not the canonical Markdown of a ticket: that is [`internal/markdown`](../../backend/internal/markdown/),
which *writes* Markdown for the export and the context ([markdown-grammar.md](markdown-grammar.md));
`internal/richtext` *reads* Markdown and writes HTML.

## The package

[`internal/richtext`](../../backend/internal/richtext/richtext.go): `HTML(src, images)` — one pure
function of the text and the images it may show, safe for concurrent use.

| Step | Does |
|---|---|
| length | a text longer than `MaxLength`, 200,000 characters, is not parsed: `plain` writes it escaped, in one `<pre>` ([below](#the-bounds)) |
| parse | `markdown`, goldmark's parser (`parser.New`) without its CommonMark defaults (`WithDefaultParsers(false)`): their parsers listed in [`bounds.go`](../../backend/internal/richtext/bounds.go) with the bounds in place, a strikethrough parser of its own, and the GFM table and linkify extensions; no task lists (their `<input>` would be one element more on the list), no heading ids |
| `rewrite` | walks the tree once: an image whose address names a raster attachment of the ticket gets that attachment's path (`attachmentImage`, by the id in `attachmentContent`'s path on any host); any other image becomes a `Link` to its address with the image's text, or — inside a link — its text alone; every link and autolink whose address, decoded and URL-escaped as the renderer writes it (`linkDestination`), has a scheme other than `http`, `https`, `mailto` is replaced by its text (`unwrap`); every other link gets `rel` `LinkRel` and `target="_blank"` |
| render | `renderHTML`, goldmark's HTML renderer (`html.New`) with the table renderer (alignment as an `align` attribute, `TableCellAlignAttribute`, which both sanitisers keep) and the strikethrough renderer, and `renderRawInline` and `renderRawBlock` set for `RawHTML` and `HTMLBlock` (`html.WithNodeRenderers`, which wins over the CommonMark renderers): the source of raw HTML written escaped, a block as one paragraph; the renderer's default would drop it and with it every word in angle brackets, `Vec<String>` included |
| sanitise | `policy`, a bluemonday policy built once (`newPolicy`): the elements and attributes of the allow-list and nothing else, the URL schemes, relative URLs, `nofollow` and `noreferrer` required, `img` `src` held to `attachmentContent` |

`attachmentContent` takes the path under either family, `/api/v1/teams/…` and `/api/v1/tenants/…`:
a text written before a tenant was called a team names its images under the old family for good
([api.md](api.md#deprecated-names)). Either way the image is shown from the path `Images` gives it
(`attachmentContentURL`), which names the team family, as every path the server writes does —
an upload's `content_url` among them, which the UI never writes into a text, but an agent or a
person who pastes it does. The reverse does not hold, an accepted gap of
the rollback window: under an image rolled back to the release before, whose pattern takes
`/api/v1/tenants/…` alone and which serves no `/api/v1/teams/…`, an image embedded by its team path
shows as a link whose address answers `404`, until the newer image runs again; nothing stored is
lost.

`Images` maps an attachment's id to the path of its bytes. The API builds it per ticket with
`imagesOf` in [`api/rendered.go`](../../backend/internal/api/rendered.go): `ListTicketImages` reads the
attachments of the tickets through their predicate, and `domain.InlineAttachment` keeps the raster
ones, the types delivered inline. A comment's attachment is its ticket's too, so a comment may show
an image uploaded to the ticket or to another comment of it.

**The allow-list is a test fixture** ([ADR 0011] D6): `allowList` in
[`richtext_test.go`](../../backend/internal/richtext/richtext_test.go), against which every output of
the tests is checked by parsing it as a browser would (`assertAllowed`). Adding an element or an
attribute is a change of `newPolicy`, of the fixture and of the security page in the same change, and
it has to stay inside what Angular's sanitiser keeps (`VALID_ELEMENTS`, `VALID_ATTRS` of
`@angular/core`), or the browser removes it again.

## The bounds

A text is rendered on every read that answers it, so what goldmark reads of it is bounded
([`bounds.go`](../../backend/internal/richtext/bounds.go)); the rules and what they leave open are
[the security page](../security/rendered-markdown.md#what-a-rendering-reads). goldmark has no bounds
of its own; the parser of `markdown` is built from its CommonMark parsers, each one that needs a bound
wrapped. goldmark v2 offers its defaults only as an extension that cannot be taken apart, so
`blockParsers`, `inlineParsers` and `paragraphTransformers` list them at the priorities of its
CommonMark extension; its strikethrough parser is unexported behind the extension, so
`strikethroughParser` is a copy of it over the exported `parser.ParseDelimiter`, whose nodes the
extension's renderer renders.

| Bound | Constant | Where |
|---|---|---|
| The text's length, in characters | `MaxLength`, 200,000 | `HTML`: a longer text goes to `plain` |
| How deep block quotes and lists nest, in blocks from the document | `maxNesting`, 32 | `nested` wraps the block quote and the list parser; its `Open` refuses a block deeper, and the line is read as if the marker were none |
| Runs of `*`, `_`, `~` read as delimiters | `maxDelimiters`, 2,000 | `counted` wraps the emphasis and the strikethrough parser under one count, `delimiters` |
| `[` and `![` read as openers | `maxLinkOpeners`, 1,000 | `links` wraps the link parser and keeps the openers still open by where they start, as goldmark keeps them: a closing bracket takes the last one, made into a link or not. An opener whose link goldmark reads whole at once (its fast path: a label of plain text on a line of at most 512 bytes) returns the link, not an opener, and is counted but not kept |
| How far a closing bracket may follow its opener | `maxLinkText`, 4,096 bytes | `links`: a closing bracket further away is text, and the opener stays open until its block ends |
| How far an inline link's destination may reach on its line | `maxDestination`, 4,096 bytes | `destinationEnds` reads it as goldmark's parser does; for one that does not end within the bound, `links` hands goldmark the line through `cutLine`, which ends it right after the `(`, and the link does not parse |
| Comments, processing instructions, declarations and CDATA sections read as raw HTML | `maxRawHTML`, 250 | `counted` wraps the raw HTML parser and counts the triggers `readsToMarker` names; a tag is not counted, its grammar ends it |
| Lines of a paragraph read for link reference definitions | `maxDefinitionLines`, 1,000 | `definitions` wraps goldmark's `LinkReferenceParagraphTransformer` |

The counts live in the parser's context, which goldmark makes per text. The parsers are listed by
hand, so a parser goldmark adds to its CommonMark defaults in a later release is not used until it is
added here; a parser listed without its wrapper fails `TestNestingIsBounded` or
`TestPathologicalInputRendersQuickly`. goldmark reads a run of emphasis or strikethrough whose closer
follows on a short line in one step (its fast path), which counts as one trigger, not two, against
`maxDelimiters`.
Changing a bound: the bound in `bounds.go`, the test at the bound, and the security page in the same
change.

## The libraries

| Library | Version | Why |
|---|---|---|
| [goldmark](https://github.com/yuin/goldmark) | v2.2.0 | CommonMark-compliant, the GFM extensions as options, actively maintained, raw HTML omitted unless asked for and dangerous URLs dropped by its own renderer — a safe default to build on —, and an AST that can be rewritten before rendering; the renderer of Hugo and Gitea. v2 separates parser and renderer and resolves character references when it parses; upstream calls v2 early in its release and keeps fixing v1 for one major version |
| [bluemonday](https://github.com/microcosm-cc/bluemonday) | v1.0.27 (2024-07-04) | the allow-list sanitiser of Go: policies per element and attribute, a tokenizer of `golang.org/x/net/html`, URL scheme checks and the `rel` requirements; the pairing with goldmark is what Gitea renders untrusted Markdown with. Released rarely — v1.0.27 is the newest tag, the last commit is of 2025-04 — as a feature-complete library is; Renovate and govulncheck watch it |

Rejected: `gomarkdown/markdown` and `blackfriday` v2 — not CommonMark, the second unmaintained —
and a sanitiser of cowork's own over `x/net/html`, which would be security code to own where a
maintained one exists. Both chosen libraries are the newest stable versions on 2026-10-05.

## Where the HTML is answered

| What | Where | Why there |
|---|---|---|
| A ticket's body | `GET …/{number}/body` (`GetTicketBody`), `{"body","body_html","version"}` with the ticket's `ETag` | a route of its own: the ticket lists carry every row's Markdown, and rendering a page of bodies is work no list needs |
| A comment's text | `body_html` beside `body` on every comment the API answers (`renderedComment`), `null` once withdrawn; a mention is plain `@Name` text beside the comment's `mentions`, the ids, so the rendering knows nothing of it and links nobody ([domain.md](domain.md#comments-and-the-activity-list); `TestMarkdownRenders`, `TestAMentionTellsThePersonAndMakesThemAWatcher`) | a comment is read in its thread a page at a time; the images are read once per page |
| A question's options and answer | `options_html` and `answer_html` beside `options` and `answer` on every question (`questionView`), the open decisions of `/me/decisions` included (`imagesOf` per team's page) | likewise |

The context document, the Markdown export, the revisions of a comment and the MCP tools stay
Markdown: they are read by models and people as text. A stored answer an `Idempotency-Key` replays
carries the HTML as it was rendered when the answer was stored.

## In the browser

[`RenderedText`](../../frontend/src/app/shared/rendered-text.ts), `<app-rendered-text [html]>`, binds
the HTML to `[innerHTML]` as a string — Angular's sanitiser runs over it; nothing calls
`bypassSecurityTrust…` — and styles it with the preset's tokens. Its styles are not encapsulated,
because `[innerHTML]` content carries no attribute of the component's; every rule is scoped under
`app-rendered-text`. The page's parts ([frontend.md](frontend.md#the-detail-page)):

- **The body**: `TicketRelations.body` loads `GET …/body` for the version of the ticket the page shows
  (`TicketRelations.version`, which the page sets from the cache) and again on a `ticket.changed` of
  the ticket that moves no version — an upload, whose image the body may show. `TicketBody` shows the
  rendering only while its `body` is the body the cache holds; otherwise — loading, failed, an older
  body — the body shows as text, never as markup. The editor stays Markdown.
- **A comment**: `CommentItem` shows `body_html`, or the text where an answer has none.
- **A question**: the detail page shows `options_html` under *Options:* and `answer_html` under
  *Answer:*; the recommendation stays text.

## Tests

| Test | Holds |
|---|---|
| `TestMarkdownRenders`, `TestHostileInputIsDefused`, `TestTheSanitiserHoldsTheAllowList`, `TestEveryOutputKeepsToTheAllowList`, `TestPathologicalInputRendersQuickly`, `TestATextBeyondTheLengthIsShownAsWritten`, `TestNestingIsBounded` ([`richtext_test.go`](../../backend/internal/richtext/richtext_test.go)) | the Markdown that renders; script tags, handlers, `javascript:`, `data:`, `vbscript:` and `file:` addresses, character-reference tricks, raw HTML, remote and foreign images, attribute break-outs, nested tags — each one's exact output; the policy on its own against HTML the renderer never makes; every output against the allow-list; 26 texts of `MaxLength` characters — nesting, runs of markers, brackets and destinations left open, raw HTML, reference definitions — each within two seconds and 128 MiB of allocations; a text one character beyond `MaxLength` as written, escaped; the nesting held to `maxNesting` |
| `TestTextsAreRenderedAndSanitisedOnTheServer` ([`api_rendered_test.go`](../../backend/test/integration/api_rendered_test.go)) | the body's route and `ETag`; the ticket's raster image shown, an SVG, another ticket's image and a remote one as links; a comment's and a question's HTML, `null` once withdrawn and without an answer; the open decisions with the ticket's images; a ticket the caller cannot see `404` |
| [`rendered-text.spec.ts`](../../frontend/src/app/shared/rendered-text.spec.ts), `ticket-body.spec.ts`, `ticket-relations.spec.ts`, `ticket-detail.spec.ts`, `comment-item.spec.ts` | Angular's sanitiser stays on; the body shows the rendering only of the body shown; the rendering loads for the version and on an upload |
| [`rendered.spec.ts`](../../frontend/e2e/rendered.spec.ts) (end-to-end) | in Chromium and WebKit, both schemes, behind the shell's content-security policy: a body's heading, table, code and link with its `rel` and `target`, the ticket's own PNG from its attachment's path and loaded, a raw `<img>` with a handler and a `javascript:` link as text with nothing run, and no refusal of the policy ([testing.md](testing.md#end-to-end-tests)) |

Not verified: how the rendered text looks in either scheme on a real screen — the end-to-end tier
asserts its markup and compares no picture of it.

[ADR 0011]: ../adr/0011-a-ticket-is-a-markdown-body-plus-first-class-open-questions.md
[ADR 0016]: ../adr/0016-attachments-live-in-s3-compatible-storage-and-are-served-only-through-the-backend.md
