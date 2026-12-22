# Writing documentation

FSC's documentation has two audiences: the people who use and develop FSC, and
the coding agents that work in the repository. This page says where each kind of
documentation lives, what belongs to which audience, how documentation is
written, and when it is updated.

## Two audiences

**Documentation for people** is complete and self-contained. It is everything
under `docs/` except `docs/agents/`, plus the `README.md` files and
[`CONTRIBUTING.md`](../../CONTRIBUTING.md). A reader who knows only these pages
can use FSC, build it, test it and contribute to it. They never link into
`docs/agents/`; `make checks` fails when one does.

**Documentation for agents** is [`AGENTS.md`](../../AGENTS.md) (`CLAUDE.md` is a
symlink to it) and `docs/agents/`. It holds only what helps an agent produce
consistent work on top of the documentation for people: the rules to follow
without exception, mistakes agents tend to make, and the checks to run before a
change is finished. It links to the pages for people for everything else and is
never the only place a fact is written down. If a page under `docs/agents/`
explains how something works, that explanation belongs in a page for people, and
the agent page links to it.

## Where documentation goes

| Topic                                                                  | Location                                                                                                                                                                              |
| ---------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| What FSC is and how its parts fit together                             | [`docs/core-concepts.md`](../core-concepts.md)                                                                                                                                        |
| A platform: its services, programming model, drivers and configuration | `docs/platform/<platform>/` (`view`, `fabric`, `chaguar`)                                                                                                                             |
| Configuration keys                                                     | [`docs/configuration.md`](../configuration.md) and the platform's `configuration.md`; the reference tests require it, see [Conventions → Configuration](conventions.md#configuration) |
| Signatures, hashes and post-quantum support                            | [`docs/cryptography.md`](../cryptography.md)                                                                                                                                          |
| Logging                                                                | [`docs/platform/view/services/logging.md`](../platform/view/services/logging.md)                                                                                                      |
| Metrics                                                                | [`docs/platform/view/services/monitoring_metrics.md`](../platform/view/services/monitoring_metrics.md)                                                                                |
| Command-line tools                                                     | `docs/reference/`                                                                                                                                                                     |
| What an operator does when upgrading from one release to the next      | `docs/upgrade/<from>-to-<to>.md`                                                                                                                                                      |
| Setting up a development environment, building, running tests, CI      | [`docs/dev/development.md`](development.md)                                                                                                                                           |
| How the code is organized and the conventions it follows               | [`docs/dev/architecture.md`](architecture.md), [`docs/dev/conventions.md`](conventions.md)                                                                                            |
| Writing unit tests and fuzz targets                                    | [`docs/dev/testing.md`](testing.md)                                                                                                                                                   |
| Writing and running integration tests                                  | [`docs/dev/integration-tests/`](integration-tests/README.md)                                                                                                                          |
| Contribution process: issues, commits, pull requests, review           | [`docs/dev/workflow.md`](workflow.md), [`CONTRIBUTING.md`](../../CONTRIBUTING.md)                                                                                                     |
| Cutting a release, release branches and backports                      | [`docs/dev/releasing.md`](releasing.md)                                                                                                                                               |
| The contract of an exported package, type or function                  | its Godoc comment                                                                                                                                                                     |
| An example or a test suite                                             | a `README.md` next to its code, linking to the guide it belongs to                                                                                                                    |

New pages are linked from [`docs/README.md`](../README.md) or from the section
page they belong to, so a reader can reach every page from the index.

### Upgrade guides

The upgrade guide of a minor release, `docs/upgrade/v<from>-to-v<to>.md`, says
what an operator or a developer has to do to upgrade from the previous minor. It
starts with opening paragraphs between its title and its first heading: what the
release changes, and whether organizations upgrade together. It ends with a
`## Checklist` section that lists every step for operators and for developers.
The release notes link to the guide on `main` instead of quoting it (see
[`docs/upgrade/releases/`](../upgrade/releases/README.md)), so a fix to the
guide after the release reaches everyone who follows the link. A guide therefore
stays in the repository after later releases, and
`go run ./scripts/release notes` refuses a minor whose guide does not exist.

## How documentation is written

Documentation, Godoc comments and standalone pages alike, describes the
**current implementation as a self-contained system**. Write for a developer who
cloned the repository today: they never saw the previous implementation, do not
know the git history, and have not read the PR or issue. If a page only makes
sense to someone who has, rewrite it.

- **Not a changelog.** Never write "previously", "before this change", "we
  changed/moved from X to Y", "formerly", "now instead of", "this replaces",
  "the old implementation" or "after the refactor". Don't explain a design by
  describing what the code used to do. The upgrade guides under `docs/upgrade/`
  are the exception: describing what changed between two releases is their
  purpose.
- **Explain why the current design exists**, in terms of today's requirements
  (correctness, concurrency, ordering, lifecycle, security, performance,
  resource ownership, API guarantees, compatibility, failure handling), and only
  when that rationale helps understand or maintain the code. Prefer _"The client
  uses X to coordinate concurrent requests and preserve ordering."_ over _"We
  previously used Y, but changed it to X."_
- **History is an input, not a subject.** Inspect commits, PRs and issues freely
  while investigating why the code looks the way it does; document the resulting
  design, not the investigation. Linking an issue for extra context is fine as
  long as the page still explains the behavior on its own.
- **Godoc** covers what an exported package, type or function represents, its
  responsibilities, guarantees, preconditions, concurrency and lifecycle
  requirements, error behavior, and semantics not obvious from the signature. It
  never says why the code changed, what the old version did or which PR
  introduced it. Comments must stay useful with no git history available. Style:
  [Conventions → Godoc](conventions.md#godoc).
- **Write for maintainers**: responsibilities and ownership, component
  relationships, important execution flows, invariants, lifecycle, concurrency
  model, error handling, resource management, extension points, and assumptions
  that must remain true. Don't narrate obvious code.
- **Style**: precise, concise, technical, factual, present tense; no narrative.

## Markdown style

Markdown files follow the [Google Markdown style guide][google-style] and
GitHub's [tips for accessible Markdown][gh-a11y]. `make docs-lint` checks every
tracked `.md` file with [markdownlint-cli2][markdownlint] and the rules in
`.markdownlint-cli2.yaml`; on every pull request, CI runs the same check with
the markdownlint-cli2 GitHub Action. The lint skips the generated release bodies
in `docs/upgrade/releases/` and the files under `testdata/`. Review covers the
rules a tool cannot check.

[google-style]: https://google.github.io/styleguide/docguide/style.html
[gh-a11y]:
  https://github.blog/developer-skills/github/5-tips-for-making-your-github-profile-page-accessible/
[markdownlint]:
  https://github.com/DavidAnson/markdownlint/blob/main/doc/Rules.md

### Structure

- A page starts with one `#` title on its first line. Sections use `##`, then
  `###`, and a heading never skips a level: screen reader users move through a
  page by its headings, so the headings must form an outline.
- Headings use `#` (ATX style), have no trailing punctuation, and are unique
  among their siblings.
- Lists are Markdown lists, with `-` for bullets and one space after the marker.
  A nested item, paragraph or code block that belongs to an item is indented to
  the item's text: 2 spaces under `-`, 3 under `1.`. Without the indentation the
  list ends, and a screen reader announces two lists.
- Number a short list that rarely changes `1.`, `2.`, `3.`. A long list that
  changes often can number every item `1.`.

### Text

- Lines are at most 80 characters. Tables, code blocks, headings and a line that
  only runs over because of a long URL are exempt. Wrap a paragraph again after
  editing it; most editors can do this (VS Code with the Rewrap extension, `gq`
  in Vim).
- Write plain language: short sentences, common words, the active voice.
- Use `_emphasis_` and `**strong**`, sparingly.
- A line break inside a paragraph is a trailing `\`, never trailing spaces.
- Use few emoji, and never several in a row. A screen reader reads out the full
  name of each one, and an emoji never carries meaning the text does not also
  say.
- Write Markdown, not HTML. GitHub alerts (`> [!NOTE]`) are Markdown.
- Set off a note or a warning as a GitHub alert, never as a paragraph that
  starts with a label such as `**Note:**`. Pick the alert by what the reader
  risks: `[!NOTE]` for information worth knowing while skimming, `[!TIP]` for
  an easier or better way, `[!IMPORTANT]` for what the reader needs to succeed,
  `[!WARNING]` for a problem that needs attention right away, and `[!CAUTION]`
  for an action that can lose data or break a deployment. Use alerts
  sparingly; a page full of them stops drawing attention to any.
- An alert's marker stands alone on the first line of the blockquote, and its
  text starts on the next line. With text on the marker line, GitHub renders a
  plain quote. An alert must also sit at the top level of the page: inside a
  list item or another blockquote GitHub renders it as a plain quote too, so
  put it before or after the list or quote. The lint checks both with a rule of
  its own, `scripts/markdownlint/alert-marker.cjs`. `make docs-lint-fix` moves
  text off the marker line; it cannot move a nested alert, so do that by hand.

### Code

- Code blocks are fenced with backticks and name their language (`go`, `bash`,
  `yaml`; `text` for output). Indented code blocks are not used.
- File names, paths, identifiers, commands and configuration keys in running
  text are inline code.

### Links and images

- Link text says where the link goes: "see [Rolling upgrades](...)", never
  "here", "click here", "link" or "more". A screen reader can list the links of
  a page out of context, and "here" tells the listener nothing.
- Link to another page in the repository by its relative path
  (`../dev/testing.md`), not by a github.com URL. Google recommends paths from
  the repository root instead; relative paths also work in forks, on release
  branches and in editors, which is why FSC uses them. A link to a heading
  points at an anchor that exists.
- A long URL, or one used several times, is a reference link, defined at the end
  of its section.
- A URL is never bare: write `[text](url)`, or `<url>` when the URL itself is
  the point.
- Use an image only when showing is clearer than describing. Its alt text
  describes what the image shows and repeats any text in it.

### Diagrams

A diagram is drawn with the tool that suits its kind:

- **Architecture, layer and topology pictures** are drawn in
  [draw.io](https://www.drawio.com/). Placement, layers and grouping carry
  their meaning, and draw.io gives control over them.
- **Sequences, flows, decision trees, state charts and timelines** are
  [Mermaid](https://mermaid.js.org/) blocks inline in the page. GitHub renders
  them, adapts them to its light and dark themes, and their source is reviewed
  like any other text.

A draw.io diagram is two files in `docs/imgs/`: `<name>.drawio`, the source,
and `<name>.svg`, the image the page shows. The name says what the picture
shows (`fsc-overview`, `view-platform`), not which page uses it. Save the
source uncompressed (File → Properties, clear Compressed) so that a change to
it can be reviewed in the diff. After every change, export the image with the
draw.io desktop app's command line:

```bash
drawio -x -f svg --theme light -b 10 -o docs/imgs/<name>.svg docs/imgs/<name>.drawio
```

`--theme light` fixes the colours. The default, `auto`, follows the reader's
operating system rather than their GitHub theme, so the two can disagree.

Every draw.io diagram follows the same style:

- The page background is white (`#FFFFFF`), so the image reads the same on
  GitHub's light and dark themes.
- Labels are plain text: no HTML labels and no word wrap, which make the export
  use `foreignObject`, which some viewers do not show. Break long labels by
  hand.
- Font Helvetica, 12 pt for labels and 14 pt bold for group titles, nested
  groups included, text
  `#333333`. The page heading is the title; the image has none.
- Boxes have square corners, no shadows, gradients, icons or logos.
- A box's fill says what it is:

  | Role                                         | Fill      | Stroke              |
  | -------------------------------------------- | --------- | ------------------- |
  | FSC component                                | `#DAE8FC` | `#6C8EBF`           |
  | Driver or extension point                    | `#FFF2CC` | `#D6B656`           |
  | Application code                             | `#D5E8D4` | `#82B366`           |
  | External system (Fabric, Chaguar, databases) | `#F5F5F5` | `#666666`           |
  | Group or boundary                            | none      | `#999999`, dashed   |
  | Note: text without a box                     | none      | none                |

- Edges are 1 px `#333333`, orthogonal, with a block arrowhead. Label an edge
  only when its meaning is not obvious.
- Names in boxes are the names the code and the documentation use.

These are the draw.io style strings for each role (Edit → Edit Style):

```text
fsc:      rounded=0;html=0;shadow=0;fillColor=#DAE8FC;strokeColor=#6C8EBF;fontFamily=Helvetica;fontSize=12;fontColor=#333333;
driver:   rounded=0;html=0;shadow=0;fillColor=#FFF2CC;strokeColor=#D6B656;fontFamily=Helvetica;fontSize=12;fontColor=#333333;
app:      rounded=0;html=0;shadow=0;fillColor=#D5E8D4;strokeColor=#82B366;fontFamily=Helvetica;fontSize=12;fontColor=#333333;
external: rounded=0;html=0;shadow=0;fillColor=#F5F5F5;strokeColor=#666666;fontFamily=Helvetica;fontSize=12;fontColor=#333333;
group:    rounded=0;html=0;shadow=0;fillColor=none;strokeColor=#999999;dashed=1;fontFamily=Helvetica;fontSize=14;fontStyle=1;fontColor=#333333;verticalAlign=top;align=left;spacingLeft=8;spacingTop=4;
note:     rounded=0;html=0;shadow=0;fillColor=none;strokeColor=none;fontFamily=Helvetica;fontSize=12;fontColor=#333333;
edge:     edgeStyle=orthogonalEdgeStyle;rounded=0;html=0;endArrow=block;endFill=1;strokeColor=#333333;strokeWidth=1;fontFamily=Helvetica;fontSize=12;fontColor=#333333;labelBackgroundColor=#FFFFFF;
```

A Mermaid diagram keeps GitHub's default theme: no `%%{init}%%` block and no
colours of its own, so that it follows the reader's theme. It starts with
`accTitle:` and `accDescr:`, which give it a title and a description for
screen readers, as alt text does for an image.

### Checking a page

Run `make docs-lint` before committing a change to Markdown; `make checks` does
not run it. It runs in Docker, like the integration tests, so no Node toolchain
is needed. `make docs-lint-fix` applies the fixes markdownlint can make itself;
it does not wrap lines. It renumbers an ordered list that a code block at column
0 splits into several lists, so indent the code block into its item first. The
markdownlint extension for VS Code reads `.markdownlint-cli2.yaml` and shows the
same findings while you edit.

## When documentation is updated

A change that leaves the documentation wrong is not finished. Update it in the
same PR, in the same commit as the code:

- Godoc when behavior or semantics change.
- The page for people from the table above when architecture, configuration,
  metrics, commands, `make` targets, CI checks or test prerequisites change.
- `AGENTS.md` or `docs/agents/` only when a rule agents must follow changes,
  after the page for people that explains it.
- Documentation for behavior that no longer exists is deleted. Historical
  wording is not kept just because it was once accurate.

Reviewers ask for the documentation update rather than filing a follow-up: the
author has the context now, and a stale guide costs every later reader.
