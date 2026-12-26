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

## Polls

1. Press **Insert a poll** in the toolbar, or put the cursor in a line and choose **Poll** in **Block type**.
2. Write the question and 2 to 10 options, then press **Save**.

- Everyone who is signed in and can view the page can vote, also when the page is locked. Each person has one vote and can change or withdraw it until the poll closes.
- You choose when results show: from the start, after the reader votes, or after the poll closes. Before that nobody sees any number, not even you, and not how many people voted.
- Readers of the public link and of sites see the question and the options. They see the numbers if you allow it and results show from the start, or the poll has closed. They never see names and cannot vote.
- A vote counts only for the poll that person saw. If the poll has just changed, Artifold shows the new one and asks them to look again; ticks on choices that did not change are kept, unless an anonymous poll now shows names: then they must choose again.
- A copy of the page and a page made from a template start without votes. Deleting the block and undoing it keeps the votes.

### Changing a poll that has votes

From the first vote on, you keep the votes when you:

- Correct the words of the question or an option. Everyone then sees “Edited after voting began”. An option cannot take the words another option had.
- Show results later or to fewer people, turn anonymity on, or allow several options.
- Move the closing time later, or press **Close now**. If results show from the start, you can also set a closing time where there was none. A closed poll cannot be opened again.

Any other change means deleting all votes; Artifold asks first, then deletes and saves in one step. Everyone then sees the day the votes were deleted, until there are new votes and for at least a week. AI tools follow the same rules. The log records who closed a poll or deleted its votes.

When you restore a saved version, Artifold restores the rest, keeps a poll that has votes as it is and names it. If that poll was deleted and the saved version has it, it comes back just as the voters saw it. When you publish a draft, you choose to keep the current poll and publish the rest.

### What anonymous means

With **Anonymous: do not show who chose what** on, Artifold shows nobody who chose what: not the author, an administrator, the API, the log or an export. Once there is an anonymous vote, turning anonymity off means deleting all votes.

Artifold cannot hide three things:

- To keep one vote per person, the server stores the user's ID next to the option, without the time of the vote. Someone who can read the database file or a backup of it can see who chose what.
- Others may guess when few people vote, when everyone chooses the same, or when they compare the numbers before and after you open the page. The last one holds for large polls too.
- People who can edit the page know whether a poll has votes, even while results are hidden. The notes that a poll was edited or its votes were deleted tell readers so too.

Deleted votes can remain in backups, and in the database file for a while.

### Polls in Markdown

```
> [!POLL multiple anonymous results=closed closes=2026-12-30T17:00:00Z]
> Which day do we meet?
> - Monday
> - Tuesday
```

Every word after `POLL` is optional: `multiple` allows several options, `anonymous` hides who chose what, `results=now` or `results=closed` sets when results show, `public` lets public readers see results, `closes=` is the closing time.

## When something is wrong

The block shows a message and keeps the source so you can fix it. Readers press **Source** to see the text behind a diagram or formula. Offline copies only have the source.
