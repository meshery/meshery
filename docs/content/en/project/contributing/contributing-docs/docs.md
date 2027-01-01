---
title: Contributing to Meshery Docs
description: How to contribute to Meshery Docs.
categories: [contributing]
---

{{% alert color="info" title="Important" %}}
Before contributing, please review the [General Contribution Flow]({{< ref "project/contributing/_index.md" >}}#general-contribution-flow).
{{% /alert %}}

Use the following steps to set up your development environment depending on your Operating System of choice, fork the repository, install dependencies and run the site locally.  You can then make changes, test locally, sign-off and commit, and push the changes made for review.

{{% alert color="info" title="Meshery Documentation Design Specification" %}}
See the [Meshery Documentation Design Specification](https://docs.google.com/document/d/17guuaxb0xsfutBCzyj2CT6OZiFnMu9w4PzoILXhRXSo/edit#) which serves to provide an overview of the tooling and approach used to create Meshery's documentation and its information architecture.
{{% /alert %}}

## Documentation Framework

Meshery documentation is built using the following components:

- Framework - [Hugo](https://gohugo.io) (Extended)
- Theme - [Docsy](https://www.docsy.dev) (imported as a Hugo module)
- Repo - [https://github.com/meshery/meshery/tree/master/docs](https://github.com/meshery/meshery/tree/master/docs)
- Site - [https://docs.meshery.io](https://docs.meshery.io)

## Set up your development environment

{{% alert color="info" title="Hugo" %}}
The Meshery Docs site is built using Hugo - a fast static site generator. Hugo is installed automatically as an npm dependency, so you only need Node.js, Go, and Dart Sass installed on your system.
{{% /alert %}}

### Prerequisites

The following tools are required to build and run the Meshery documentation site locally:

- [Node.js](https://nodejs.org/) (LTS recommended)
- [Go](https://go.dev/dl/) (required for Hugo modules)
- [Dart Sass](https://gohugo.io/functions/css/sass/#dart-sass) (required to transpile the site's stylesheets)

{{% alert color="light" title="Note" %}}
The commands below use `make`. If `make` is not available on your system (for example, on Windows), run `npm install` in place of `make setup` and `npm run site` in place of `make site`.
{{% /alert %}}

{{% alert color="light" title="Note" %}}
In case of any installation issues, use the [discussion forum](https://discuss.meshery.io/).
{{% /alert %}}

### Get the code

- Fork and then clone the [Meshery repository](https://github.com/meshery/meshery)

  <pre class="codeblock-pre"><div class="codeblock">
  <code class="clipboardjs">git clone https://github.com/YOUR-USERNAME/meshery
  </code>
  </div></pre>

- Change to the docs directory

  <pre class="codeblock-pre"><div class="codeblock">
  <code class="clipboardjs">cd meshery/docs
  </code>
  </div></pre>

- Install dependencies

  <pre class="codeblock-pre"><div class="codeblock">
  <code class="clipboardjs">make setup
  </code>
  </div></pre>

  This runs `npm install`, which installs Hugo Extended and all other required dependencies.

### Reduce the first download (optional)

The first time you serve the site, Hugo downloads the full Git history of [layer5io/docs](https://github.com/layer5io/docs), which is about 2.3 GB. It shows only `downloading modules` while this runs, so it can look stuck.

To avoid this, use a small local copy of the module. Run these commands from the _docs_ folder:

```bash
# Get only the needed folders, at the commit pinned in go.mod
# (if go.mod pins a tagged release, such as v1.2.0, replace the checkout
# line below with: git -C "$HOME/layer5-docs" checkout v1.2.0)
git clone --filter=tree:0 --no-checkout https://github.com/layer5io/docs "$HOME/layer5-docs"
git -C "$HOME/layer5-docs" sparse-checkout set assets/scss layouts
git -C "$HOME/layer5-docs" checkout "$(awk '/layer5io\/docs/ {print $2}' go.mod | cut -d- -f3)"

# Use the local copy, without changing go.mod
export GOWORK="$HOME/layer5-docs/go.work"
go work init .
go work edit -replace github.com/layer5io/docs="$HOME/layer5-docs"
unset GOWORK
```

Then set this variable in each terminal where you build or serve the site:

```bash
export HUGO_MODULE_WORKSPACE="$HOME/layer5-docs/go.work"
```

### Serve the site

- Serve the site locally.

  <pre class="codeblock-pre"><div class="codeblock">
  <code class="clipboardjs">make site
  </code>
  </div></pre>

  This runs `hugo -e dev -DFE --minify server`, which serves the site with draft and future content enabled. The site will be available at `http://localhost:1313`.

- To build the site without serving:

  <pre class="codeblock-pre"><div class="codeblock">
  <code class="clipboardjs">make build
  </code>
  </div></pre>

### Using Docker

If you have Docker and `make` installed on your system, then you can serve the site locally. This doesn't require the need to install _Hugo_, _Node.js_, or _Go_ on your system.

{{% alert color="info" %}}
This may not work in Windows.
{{% /alert %}}

Run the following command from the _docs_ folder.

```bash
make docker
```

This runs `docker compose watch`, which builds and serves the site inside a container.

The initial startup may take several minutes while Hugo downloads modules and builds the site. Once ready, the site will be available at <http://localhost:1313/>.

### Using Gitpod
- Ensure you have an account on <a href="https://www.gitpod.io/" class="meshery-light">Gitpod</a> and add the <a href="https://chromewebstore.google.com/detail/gitpod/dodmmooeoklaejobgleioelladacbeki" class="meshery-light">Gitpod extension</a> to your browser.
- Open your forked Meshery repository on GitHub.
- Click on the "**Gitpod**" button in the top right corner of the repository page (it is only visible with the <a href="https://chromewebstore.google.com/detail/gitpod/dodmmooeoklaejobgleioelladacbeki" class="meshery-light">Gitpod browser extension</a> installed).

{{% alert color="dark" title="About Gitpod" %}}
Gitpod will automatically clone and open the repository for you in a browser-based version of Visual Studio Code. It will also automatically build the project for you on launch, comes with Docker and other tools pre-installed, making it one of the fastest ways to spin up a development environment for [Meshery](https://github.com/meshery/meshery).
{{% /alert %}}

- After opening the project on Gitpod, change to the docs directory.

  <pre class="codeblock-pre"><div class="codeblock">
  <code class="clipboardjs">cd docs
  </code>
  </div></pre>

- Install dependencies and serve the site.

  <pre class="codeblock-pre"><div class="codeblock">
  <code class="clipboardjs">make setup
  make site
  </code>
  </div></pre>

You should be able to access the site on port `1313`. If you want to access it in your localhost, read the [docs for port-forwarding using ssh](https://www.gitpod.io/docs/configure/workspaces/ports#local-port-forwarding-via-ssh).

### Using GitHub Codespaces

- Ensure you have an account on <a href="https://www.github.com/" class="meshery-light">GitHub</a>
- Open your forked Meshery repository on GitHub.
- Click on the "**Code**" button of your forked repository; it will give you the option to open the project in GitHub Codespaces.

{{% alert color="dark" title="About GitHub Codespaces" %}}
GitHub Codespaces will automatically clone and open the repository for you in a browser-based version of Visual Studio Code. It comes with pre-installed tools which are quite helpful to spin up the development environment for [Meshery](https://github.com/meshery/meshery).
{{% /alert %}}

- After opening the project on GitHub Codespaces, change to the docs directory.

  <pre class="codeblock-pre"><div class="codeblock">
  <code class="clipboardjs">cd docs
  </code>
  </div></pre>

- Install dependencies and serve the site.

  <pre class="codeblock-pre"><div class="codeblock">
  <code class="clipboardjs">make setup
  make site
  </code>
  </div></pre>

You should be able to access the site on port `1313`. If you want to access it in your localhost, click the `code` button on your forked repository and select open with Visual Studio Code under your GitHub Codespace. This launches a GitHub Codespace instance on your local machine and connects it to the remote GitHub Codespace environment. After that, run `cd docs` and then `make setup && make site` to start the development server on port `1313`.

### Make Necessary Changes
- Make changes as required based on the issue you are solving.
- Ensure to verify that your changes reflect correctly by serving the site locally using `make site`.
- Before writing or restructuring a page, decide whether it is a tutorial, a how-to guide, a concept, or reference. See [Choosing a Content Type]({{< ref "project/contributing/contributing-docs/content-types" >}}).

{{% alert color="light" title="Note" %}}
Never move, rename, merge, or delete a published page without a redirect. In Hugo, add the old URL (trailing-slash form) to the `aliases` field in the front matter of the page that now holds the content, and keep any aliases the old page already had. Do not add an alias that matches the URL of another published page.
{{% /alert %}}


### Create a Pull Request

- After making changes, don't forget to commit with the sign-off flag (-s)!

  <pre class="codeblock-pre"><div class="codeblock">
  <code class="clipboardjs">git commit -s -m "my commit message w/signoff"
  </code>
  </div></pre>

- Once all changes have been committed, push the changes.

  <pre class="codeblock-pre"><div class="codeblock">
  <code class="clipboardjs">git push origin [branch-name]
  </code>
  </div></pre>

- Then on GitHub, navigate to the [Meshery repository](https://github.com/meshery/meshery) and create a pull request from your recently pushed changes!

---

- _See the [Meshery Documentation Google Doc](https://docs.google.com/document/d/17guuaxb0xsfutBCzyj2CT6OZiFnMu9w4PzoILXhRXSo/edit) for additional reference._

## Using the features of Meshery Docs

### Linking to Pages and Assets

**Internal content pages** use Hugo's `ref` shortcode:

```md
[About]({{</* ref "about.md" */>}})
```

**Page-bundle assets** use standard relative paths. For assets adjacent to `index.md` or `_index.md`, or inside that page bundle:

```md
![Architecture](./images/your-image.webp)
<img src="./images/your-image.webp" />
```

A page that carries its own images belongs in a leaf bundle - `<page>/index.md` beside `<page>/images/`, the way `concepts/architecture/operator/` is laid out. A plain `<page>.md` publishes at `<page>/`, one level below the directory it was written in, so a relative path from it to a sibling `images/` directory 404s. Either move the page into a leaf bundle or reference the image from `static/`.

**Global shared assets** under `static/` use the `static` shortcode:

```md
{{</* static "images/logo.png" */>}}
```

Do not use raw root-relative page links like `[About](/about/)`. External links (starting with `http://`, `https://`, `mailto:`, `tel:`, `#`) should be kept unchanged.

### Clipboard Feature

Most popular clipboard plugins like Clipboard JS require the manual creation of a new ID for each code snippet. A different approach is used here. For code snippets, we either use html tags or markdown in the following manner:

```
<pre class="codeblock-pre"><div class="codeblock">
<code class="clipboardjs">code_snippet_here</code>
</div></pre>
```

You can also use the `code` shortcode created for this feature to make it easy to use. It can be used by passing the code snippet to it.

If the code snippet does not contain any special characters then, it can be used directly as below:
```
{{</* code code="code_snippet_here" */>}}
```

If the code snippet has special characters then use backtick delimiters:

```
{{</* code code=`code_snippet_here` */>}}
```

Don't use `code` shortcode when the snippet is in between an ordered list, this breaks the order and next item in the list will start numbering from 1. Instead, use `<pre class="codeblock-pre">...</pre>` method described above.

**A full block:**
````markdown
```
code snippet
```
````

**Inline formatting:**

{{< code code="`code snippet`: `code snippet`" >}}

**Language specific:**

{{< code code=`(language name)
code snippet
` >}}

Whenever the code tags are detected, the clipboard javascript file is automatically loaded. Each code element is given a custom id and a clipboard-copy icon to copy the content.

### Light and Dark Modes

Meshery Docs supports light mode, dark mode, and the operating system preference.
The active theme is represented by the `dark-mode` class on the `body` element.

#### Theme selection and persistence

- `docs/layouts/_default/baseof.html` applies the saved or system theme before
  the page content is rendered to avoid a flash of the wrong theme.
- `docs/static/js/navbar.js` handles the `#mode-toggle-btn` button and stores
  the selection in `localStorage` under the `mode` key. The values are
  `light-mode` and `dark-mode`.
- When `mode` is not set, the site follows `prefers-color-scheme`. Changes to the
  operating system theme are applied only while no explicit choice is stored.
  If `window.matchMedia` is unavailable, the site defaults to dark mode.
- Theme changes are synchronized across open tabs through the `storage` event.
- The early theme script exposes `window.applyDocsTheme` so the navbar script can
  reuse the same class and image update logic.

The toggle is rendered in `docs/layouts/partials/header.html`. Images that need
separate light and dark variants use the `logo-dark-light` class with
`data-logo-for-dark` and `data-logo-for-light` attributes.

#### Styling files and variables

Theme colors are defined in `docs/assets/scss/_root-variables.scss`:

- `:root` contains the default light-mode variables.
- `.dark-mode` overrides colors, backgrounds, shadows, sidebar colors, and code
  colors for dark mode.
- Component-specific overrides, such as the dark sidebar search field, live in
  `docs/assets/scss/_sidebar.scss` under `.dark-mode .sidebar-container`.

Use the existing CSS variables instead of hard-coded colors so components work
in both themes. For example, use `var(--color-secondary-dark)` for primary text,
`var(--background-light)` for page backgrounds, and `var(--brand-color)` for
brand accents. When adding a new theme-aware color, define its light value in
`:root` and its dark value in `.dark-mode`.

#### Debugging theme issues

1. Toggle the theme and confirm that `body` gains or loses the `dark-mode` class.
2. Inspect `localStorage.mode` to verify whether an explicit choice is stored.
3. Check the computed value of the relevant CSS variable in browser developer
   tools rather than only inspecting the SCSS source.
4. Test with `localStorage.mode` cleared and the page reloaded to follow the operating system setting.
5. Verify both themes at desktop and mobile widths, including images and
   component-specific overrides.

## Documentation Contribution Flow Summary

{{% alert color="light" title="Note" %}}
For contributing `mesheryctl` reference section, refer [Contributing CLI]({{< ref "project/contributing/cli" >}})
{{% /alert %}}


The following is a concise summary of the steps to contribute to Meshery documentation.

1. Create a fork, if you have not already, by following the steps described [here]({{< ref "project/contributing/contributing-gitflow.md" >}})
2. In the local copy of your fork, navigate to the docs folder.
   `cd docs`
3. Create and checkout a new branch to make changes within
   `git checkout -b <my-changes>`
4. Edit/add documentation.
   `vi <specific page>.md`
5. Add redirect link on the old page (only when a new page is created that replaces the old page). In Hugo, use the `aliases` frontmatter field.
6. Run site locally to preview changes.
   `make site`
   Once you open the pull request, CI also builds a preview and comments its link on the pull request (`https://meshery.github.io/docs-preview/pr-preview/pr-<number>/`).
7. Commit, [sign-off]({{< ref "project/contributing/_index.md" >}}), and push changes to your remote branch.
   `git push origin <my-changes>`
8. Open a pull request (in your web browser) against the repo: https://github.com/meshery/meshery.

### Navigation Sidebar

The sidebar is generated from the content tree under `content/en/`. There is no navigation data file to edit: a page appears in the sidebar because of where its file lives.

- A directory with an `_index.md` is a **section**. It shows as a parent entry in the sidebar.
- Pages and subdirectories inside that directory show as its children. Nesting directories nests sidebar entries.

For example, these files, with each `title` set to the label shown below:

```
content/en/group1/_index.md
content/en/group1/thing1/_index.md
content/en/group1/thing1/subthing1_1.md
content/en/group1/thing1/subthing1_2.md
content/en/group1/thing2.md
content/en/group1/thing3.md
```

produce this sidebar:

```
    Group 1
      Thing 1
       Subthing 1.1
       Subthing 1.2
      Thing 2
      Thing 3
```

Use front matter to control how a page or section is listed. `layouts/partials/sidebar-nav-tree.html` prints `.LinkTitle` and sorts siblings by `weight`, then by title.

| Field | Effect |
|---|---|
| `title` | The sidebar label, unless `linkTitle` is set. Also the page heading. |
| `linkTitle` | A shorter label for the sidebar. The page heading still uses `title`. |
| `weight` | Order within the parent section, lowest first. Entries with the same weight are sorted by title. An entry with no weight counts as `0`, so it sorts after negative weights and before positive ones. |
| `toc_hide: true` | Keeps the page or section out of the sidebar. The page is still published and reachable by URL. |
| `manualLink` | Points the sidebar entry at another URL instead of the page itself. Use `manualLinkRelref` instead for a docs path; Hugo resolves it with `relref`. If both are set, `manualLink` wins. The visible label stays `linkTitle` or `title`. |

```yaml
---
title: Contributing to Meshery Docs
linkTitle: Docs
weight: 20
---
```

To add a page to the sidebar, create the Markdown file in the section it belongs to and set `weight` if its position matters.

`layouts/partials/sidebar-nav-tree.html` renders the tree. `layouts/partials/sidebar-tree.html` calls that partial. When the site has at least `sidebar_cache_limit` pages (2,000 by default; the published docs site does), `sidebar-tree.html` publishes the tree once as a fingerprinted `sidebar/nav-*.html`. `layouts/partials/sidebar.html` fetches that file, mounts it, and marks the current page active in the browser. Below the limit the same tree is rendered inline, and the active entry is marked during the build. A sidebar change therefore shows up on every page at once, and a page's own HTML does not grow with the size of the docs. See [Publishing Meshery Docs]({{< ref "project/contributing/build-and-release.md#publishing-meshery-docs" >}}) for why this matters.

### Alerts

{{% alert color="info" title="What is an alert?" %}}
An alert is a box that can stand out to indicate important information. You can choose from levels success, warning, danger, info, and primary. This example is an info box, and the code for another might look like this:
{{% /alert %}}

{{< code code=`{{% alert color="info" title="Here is another!" %}}
{{% /alert %}}` >}}

Just for fun, here are all the types:

{{% alert color="warning" %}}
This is a warning
{{% /alert %}}
{{% alert color="danger" %}}
This alerts danger!
{{% /alert %}}
{{% alert color="success" %}}
This alerts success
{{% /alert %}}
{{% alert color="info" %}}
This is useful information.
{{% /alert %}}
{{% alert color="primary" %}}
This is a primary alert
{{% /alert %}}
{{% alert color="secondary" %}}
This is a secondary alert
{{% /alert %}}

{{% alert color="light" %}}
This is a light alert
{{% /alert %}}
{{% alert color="dark" %}}
This is a dark alert
{{% /alert %}}

#### alert shortcode

Meshery Docs uses the `alert` shortcode (provided by the Docsy theme) to provide consistent formatting for notes, warnings, and various informative callouts intended for the readers.

To use the `alert` shortcode feature in our documentation include the following code:

{{< code code=`{{% alert color="info" title="Here is another!" %}}
{{% /alert %}}` >}}


Other supported alert colors include `warning`, `danger`,`success`,`primary`, `secondary`, `light`, `dark` .


### Image Handling

Control image display in documentation pages using the following methods.

#### Default Image Size in Markdown Format

Using the Markdown image syntax:

{{< code code="[![Image Title](./images/your-image.png)](./images/your-image.png)" >}}

This renders as:

{{< code code=`<a href="./images/your-image.png">
    <img src="./images/your-image.png" alt="Image Title">
</a>` >}}

**Effect:**
- Image is displayed at its original resolution, limited by global CSS (`max-width: 90vw; max-height: 90vh; height: auto; width: auto;`)
- On larger screens (`min-width: 1200px`), image width can be up to `1200px`
- Clickable, opening in Lightbox if the format is supported

#### Custom Image Size (for Control)

If you need to specify dimensions, use:

{{< code code=`<a href="./images/your-image.png">
    <img src="./images/your-image.png" style="width:500px; height:auto;" alt="Image Title">
</a>` >}}

**Effect:**
- Image width is fixed at `500px`, maintaining aspect ratio
- If `500px` exceeds `90vw`, it will be constrained to `90vw`
- Clickable, opening in Lightbox for full-size viewing

### Quotes

You can include block quotes to emphasize text.

> Here is an example. Isn't this much more prominent to the user?

## Development

### Adding Integration Specific Information to Individual Integration Pages

Integration pages ([example]({{< ref "extensions/models/aws/index.md" >}})) are automatically generated, however, integration specific documentation is often needed.

The [modelscustominfo](https://github.com/meshery/meshery/tree/master/docs/data/modelscustominfo) directory holds this custom content as Hugo data files. Follow these steps:

1. Create a YAML file in `docs/data/modelscustominfo/`.
2. Name the file after the `title` of the model page, in lowercase, with spaces replaced by hyphens. The model page layouts look up the file using this key, and they keep every other character in the title, including punctuation, so match the title exactly apart from case and spaces.
3. Put the content under a single `content` key. The value is HTML, and it is rendered on the model page below the list of components.

{{% alert color="warning" title="Use YAML, not Markdown" %}}
Hugo reads every file in `data/` as a data file. A Markdown (`.md`) file in `data/modelscustominfo/` stops the whole site build with `unmarshal of format "" is not supported`.
{{% /alert %}}

Example:

file: `data/modelscustominfo/aws-ec2.yml`

```yaml
content: |
  <h1>How to Deploy AWS EC2 Instances with Meshery</h1>
  <p>Learn how to configure, deploy, and manage AWS EC2 instances using Meshery.</p>
```

The AWS EC2 model page has the title `AWS EC2`, so its file is `aws-ec2.yml`. The HTML in `content` is displayed on the [AWS EC2 Integration Page]({{< ref "extensions/models/aws-ec2-controller/index.md" >}}).

### Suggested Reading

Disable suggested reading by setting the `suggested-reading` frontmatter variable to `false`.

### Editable Intra-page Table of Contents Toolbar

Control the display of this intra-page navigator with either page level or layout level frontmatter variables:

`display-toolbar`

Set to `true` (make "editable" toolbar visible) or `false` (hide "editable" toolbar)

### `if` conditional

In Hugo templates, conditionals are written using Go template syntax:

{{< code code=`{{ if eq .Params.title "Awesome Shoes" }}
  These shoes are awesome!
{{ end }}` >}}

If the condition is true, the output would be:

```
    These shoes are awesome!
```

### `range` loop

The `range` action iterates over a collection. It is written in the following manner:

{{< code code=`{{ range .Pages }}
  {{ .Title }}
{{ end }}` >}}

The output produced by the above code snippet would list the titles of all pages in the current section.

### Comment

In Hugo templates, comments are written using Go template comment syntax:

{{< code code=`{{/* This is a comment */}}` >}}

Any content inside `{{/* */}}` will not be rendered in the output.

### Partial

Partials are used to include reusable template fragments. They are written in the following manner:

{{< code code=`{{ partial "header.html" . }}` >}}

### Shortcode

Shortcodes are reusable content snippets that can be used in Markdown files. They are written in the following manner:

{{< code code=`{{</* shortcode-name param="value" */>}}` >}}

### Variable

In Hugo templates, variables are defined using the `:=` operator:

{{< code code=`{{ $variable1 := true }}` >}}

Two helpful resources:

1. Hugo Docs - [https://gohugo.io/documentation/](https://gohugo.io/documentation/)
2. Go Template Docs - [https://pkg.go.dev/text/template](https://pkg.go.dev/text/template)
