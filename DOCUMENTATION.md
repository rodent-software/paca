# Documentation

The site is built with MkDocs from `docs/` using the Rodent MkDocs theme
package pinned in `requirements.txt`. The theme provides the shell, navigation,
search, assets, Pygments code colours, Mermaid, the 404 page, and the shared
Open Graph/Twitter metadata. Keep project-specific templates in
`docs-overrides/`; currently that is only the Paca 404 page with the Buffon
paca plate.

Build the site the way the verify workflow does before you rely on the rendered
result:

```sh
python3 -m venv .venv-docs
. .venv-docs/bin/activate
pip install -r requirements.txt
mkdocs build --strict
```

`mkdocs serve` rebuilds the site while you edit. Its navigation is the `nav`
list in `mkdocs.yml`, so a new page needs an entry there as well as a link.

Static page images live under `docs/assets/`, not in the theme override. Diagrams
can be Mermaid source in the page or static images when they also need to appear
in the README. The social card at `docs/assets/social-card.png` is the Open
Graph and Twitter image configured by `theme.social_card` in `mkdocs.yml`.

The article is the flexible grid column. Both side columns sit at the top of
the page and scroll with it: the page is one scroll, with no pinned bar or
independently scrolling column. The page outline on the right is hidden below
1360px, where the article takes that width.

## Page shape

A guide starts with prerequisites, then numbered steps with a visible result, a
failure section if the steps can fail, and two or three next links. A reference
has a definition, a table or signature, one complete example, and the edge
cases. When a page grows, put the reference
half in indented H3 subsections at the bottom instead of adding a page; keep the
task path at the top so the page still reads in order.

Facts have one home. A guide may show a minimal config snippet; the reference
owns every key, default, and limit. Do not repeat a default in both places.

## Components

| Markdown | Use for |
|---|---|
| `!!! note`, `!!! tip`, `!!! warning`, `!!! danger` | A caveat at the point of decision; danger is for secrets, restore, and irreversible actions |
| `.start-grid` / `.start-card` | The three jobs a reader can arrive with, on the overview only |
| `<div class="mermaid" data-source="...">` in `<figure class="doc-figure">` | A Mermaid diagram with a caption; set `mermaid: true` in the page front matter |
| `<img src="…">` in `<figure class="doc-figure">` | A static screenshot or diagram with a caption; use a page-relative path to `docs/assets/` |

Mermaid diagrams are source rendered in the browser. A page that uses one sets
`mermaid: true` in its front matter, and the theme loads `mermaid.min.js` only
for that page. Put the source in the `data-source` attribute as one line with
`;` between statements, and escape quotes and `<br/>` as HTML entities. Keeping
the source out of the element's text means MkDocs search does not index graph
syntax. Keep labels short: Mermaid sizes nodes to their text, but a subgraph
title wider than its contents can still be clipped.

Reach for a table first when the content is an inventory, a client/credential
matrix, or a list of paths. Mermaid is for a process with arrows; a table wraps
and stays readable on a phone.
