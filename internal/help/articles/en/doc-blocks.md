# Callouts, folding sections, code, diagrams and formulas

Block types that make a document easier to read. All of them work in drafts, suggestions, history and Markdown.

## Callouts

1. Put the cursor in a paragraph.
2. In **Block type**, choose a callout: **Note**, **Tip**, **Warning** or **Danger**.

In Markdown a callout is a quote that starts with `[!NOTE]`, `[!TIP]`, `[!WARNING]` or `[!CAUTION]`.

## Folding sections

1. Put the cursor in a heading.
2. In **Folding section** next to **Block type**, choose open at first or closed at first.

- The arrow before the heading closes or opens everything up to the next heading of the same or a higher level. Only you see that change; the next visit starts from the saved state again.
- Links, the table of contents and comments open the section they lead to. So does the browser's own page search, where the browser supports it.
- Print and PDF always show everything.

## Code blocks

- Type three `` ` `` at the start of a line to make a code block, then choose the language at the top of the block to colour it.
- **Copy** takes all the code in the block.
- Older browsers show the code without colours; the content is the same.

## Diagrams

Choose the language **Diagram (Mermaid)** and type the diagram. The picture shows below as you type. For example:

```
flowchart LR
A[Write] --> B{Approved?}
B -->|Yes| C[Publish]
```

Artifold draws flowchart, sequenceDiagram, erDiagram and classDiagram, up to 200 nodes and 300 links.

## Formulas

Choose the language **Formula (LaTeX)** and type the formula, for example `\frac{a}{b}`. A formula is at most 4000 characters and cannot define commands of its own.

For several lines, put them between `\begin{aligned}` and `\end{aligned}`, separated by `\\`. Anywhere else `\\` does not break the line, and the block tells you so.

## When something is wrong

The block shows a message and keeps the source so you can fix it. Readers press **Source** to see the text behind a diagram or formula. Offline copies only have the source.
