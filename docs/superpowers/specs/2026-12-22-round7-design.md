# Round 7 (7 items)

The owner approved all seven, with one condition: nothing here may depend on a third-party service at run time. Libraries are allowed when pinned and shipped with the server. Existing integrations stay as they are.

Order: item 1 first and reviewed before anything else touches the document runtime; 4, 7 and 2 beside it because they live elsewhere; then 5, 6 and 3. Migration numbers: 41 item 1, 42 item 2, 43 item 5, 44 item 6 if it needs one, 45 item 4 if it needs one.

## 1. Several people typing in one block

Today a text edit replaces the whole `runs` of a block, a focused block ignores remote changes until it loses focus, and typing on overwrites them.

**Approach.** Three-way merge inside the store transaction. Rejected: a CRDT library (a second stored format, a content migration, and changes to search, export, drafts, history and MCP) and a client-only merge guarded by `if_seq` (starves with several typists, and leaves other clients to overwrite). The stored format does not change.

- **Op:** a patch may carry `base`, beside `if_seq` and never inside `fields`: the value of each merged field (`runs`, `rows`) the edit started from. An op without `base` keeps today's last-write-wins, for old tabs, MCP and edits stored by the apps.
- **Merge:** base, ours and current, by whole words with formatting; letters are compared only inside one changed place that lies in one word. Text inserted inside a range someone else deleted is kept. Inserts at the same place keep a fixed order, the same for everyone. The server broadcasts the merged record.
- **Words, not letters, and no edit steps** (changed after the correctness review): a letter diff matched letters that only happen to be equal, so `alpha` retyped to `delta` lost letters to someone's delete, and the repair for that brought deleted words back. A retyped word is now one unit: it stays whole or goes whole, and an equal change made by both sides counts once. Sending the browser's own edit steps was rejected: the stored edits of the apps, undo after others typed, IME and paste would still need a diff against the page, and steps need every step in between to be replayed.
- **Moves are ops of their own:** `split {id, to, data, offset, base}` and `join {id, to, apart}`. The server cuts or joins the text as it is now, so a split or a join lands whole or is refused whole, and the same split or join by two people is done once.
- **Following moved text:** an op with an id carries `seen`, the page `seq` it was made on. Splits and joins are logged (`live_moves`, migration 41), and text typed on an older `seq` is merged where that text went. Ids start with a mark of the tab and a count, so a tab's own moves, which its later ops already know, are not followed. A logged move keeps up to 500 characters of text at each side of a join's seam (the newest 100 joins), so a followed edit is placed by position beside the words it stood beside, never by a search for equal words. The browsers get the moves with each batch and after a reconnect, and follow with the same code, so the text shown at once is the text the server will make.
- **Restore:** a base value of `null` means "put back what is missing". Undo of a delete uses it, so it never replaces words written since, and two people undoing the same delete get the text once.
- **Permissions:** stamping, suggest-only checks and validation run on current to merged. `base` is untrusted input: it is validated like content, size-capped, and never decides what a person may change.
- **Exactly once:** a merge sent twice inserts twice, and nothing deduplicates posts today. Every op with `base` carries an op id made by the client. The store records applied ids in the same transaction (migration 41) and answers a repeat as applied without applying it. The id travels in `unsentOps()`, so a replay by the apps days later is covered; ids are kept at least 60 days and pruned with the tombstones. An id belongs to the page and author.
- **Outbox:** the local view uses the same merge for ops with `base`. Two queued text ops fold only when the later base equals the earlier result, keeping the earlier base. An op in flight is resent unchanged.
- **Undo** (changed after the third correctness review): the browser works the step out itself against the text it shows, and sends what comes out as ordinary edits with `base`, so the server has no rule for undo. The step first follows the splits and joins made since. A split and the join that took it back cancel out, so after its later steps are undone a person's own moves no longer count, and only other people's moves are followed. The way back is made from what the step really changed, not from the step as it was written: redo restores the blocks the undo touched, also when someone else had split them. One press takes one step: a step of which nothing can be done any more says so and never falls through to an older one. A step made of several edits does the parts that are still possible.
- **Order after a split:** once the author's own split cut a block, the text behind the cut belongs to the new block, also the part someone else had split off. A join goes to the nearest part above the block that is joined, never to one below it.
- **Deleted after a split:** when the block an edit names is gone, but a part split off from it is still there, the edit goes to that part.
- **Numbers:** digits with `. , / : -` between them are one word. When both sides changed one, both numbers stay, side by side.
- **Old tabs:** `hello.build` names the page code the server gives out. A tab of an editor whose first connection named another build shows "Có bản mới, tải lại trang" and goes on working. A tab that was loaded just before a deploy and connected just after it is not noticed.
- **Focused block:** remote changes are painted while the caret and selection stay on the same characters. During IME composition they wait until it ends; Vietnamese input is a required test.
- **Tables:** `rows` is merged per cell, then by words in a cell. Added or removed rows and columns are merged when that is unambiguous; otherwise the structure change wins and typed text is not lost silently.
- **Structure:** splitting, joining or deleting a block while someone types in it must not drop their text silently. The builder decides each case, writes it here and tests it.
- **Suggestion mode and drafts** keep their rules; publishing a draft uses the same merge for blocks where both sides changed text without overlap.
- **Parity:** Go and JS run one shared fixture file, including emoji and combining marks (UTF-16 against runes). The diff cost is capped; past the cap the block falls back to a coarse merge that keeps both texts. A second shared file replays recorded rounds through the Go store and the simulated server of the browser test.

**Structure decisions** (one rule: a removal removes only what the remover saw):

| Case | Result |
|---|---|
| Delete a block while someone types in it | A delete carries `base`. If text arrived that the deleter had not seen, the block stays with only that text; otherwise it goes. |
| Type in a block that is already gone | The op is skipped; the browser puts only the words typed since into a new block of the same type at the old place, with the caret, and says so. A person who may only suggest gets the notice, since they cannot create blocks. |
| Split | Text typed meanwhile goes to the part it was typed in; text typed exactly at the cut stays in the head, what replaced the text after the cut goes to the tail. |
| Both press Enter at the same place | Two splits, so one empty line lies between; no text is doubled. |
| Join | The previous block gets the text as it is on the server, with what others typed. A space is added when the words of two people would otherwise touch. |
| Both join the same blocks | Done once. |
| A split or join carries a pending suggestion along | The suggestion keeps its author, who can still withdraw it. |
| Someone types in an empty block that is joined away | No text moved, so nothing is followed: the words go into a new block, with the notice. A caret that only stood there moves to the end of the block above, without a notice. |
| Two people delete one block, or join the same blocks | Done once; the second gets no notice, since what they wanted has happened. |
| Undo of a delete | Text counts as already back only when every word is there; otherwise the missing words are put back. In a table, half of its words are enough. |
| Lines pasted into a block that is gone | The first and last line come back as new blocks at their old places, in order. |
| Change of type, Markdown shortcut, move | A patch of `type`, `level`, `checked` or `at` only, so it never carries text. The focused block shows a new type once it loses focus. |
| Two inserts at one place | The later arrival goes first, each as one piece. |
| Both make the same change | It counts once: the same deletion, the same correction, the same words inserted at one place. |
| Both retype one word differently | Both words are kept whole, side by side. |
| One retypes a word, the other deletes it | The new word stays whole. |
| Accept or reject a suggestion | The op names it (`settles`). When someone else already settled it, the op is skipped and the browser says so. |
| Format | A mark changed by one side wins over the unchanged side; when both changed it, the later one wins. |
| Table with the same number of rows or columns | Paired by place, then merged per cell. |
| Table with a different number | Equal rows (columns) at both ends are paired, the rest by place. Rows added by both are both kept. |
| Row or column removed while a cell is typed | It stays with only the newly typed text; without such text it goes. |
| Undo | An own history per open page: typing within one second is one step. Undo of a created block deletes it with `base`; undo of a delete puts back only what is missing if the block still exists. Accepting or rejecting suggestions is not undoable. |
| Composition (Vietnamese input) | The focused block is not repainted, moved or removed until it ends; the edit is then merged from the text the person saw. A Markdown shortcut is looked for in the merged text. |
| Right to edit lost while typing | Unsent words are dropped and the browser says so. |
| Caret in a text someone corrects, splits or joins | What was typed is handed over first, then the change is shown at once and the caret goes with the text around it, through any number of splits and joins. At the end of a changed word it stays at the end, at the start at the start. During composition this waits until it ends. |
| Draft publish | Merged only when the changed places neither overlap nor touch, the block kind is unchanged and no suggestion is pending; otherwise the person picks, as before. |

**Limits.** 500,000 diff steps per field and 4,000,000 per batch; past the steps the changed middle is kept from both sides. One batch of any kind may merge into, or rewrite again, at most 10 MB of stored records; the first plain write of each record is free, so seeds, imports and restores never reach it. Ids and moves are remembered 60 days. Text is followed through at most 100 moves on the page since the edit and 8 blocks, and one batch reads at most 512 KB of text for it. Past that the edit applies to its own block only, and the reply names it (`unfollowed`), so the browser asks the person to check that text; when that block is gone, the browser puts the words into a new block and says so.

**What a hostile client can do.** `base`, `seen`, `to` and `offset` are checked for shape and size, and the result is validated and stamped like any edit, so they only choose where the sender's own text lands. An old or invented `seen` meets the limits above: 100 edits at the worst allowed shape take about 0.6 s, 0.45 s of it the plain merge. Only someone who may edit can split or join, a split only makes a new block, and a move that carries no text, has no id, or is past the daily count is not logged. The tab mark of an id is joined with the user id, so nobody can pass as another person's tab. The count in an id only decides which of the sender's own moves are followed. The text kept with a move is text of the page; it goes only to people who may open the page as members, never to public readers, and is bounded to 100 joins a page.

**Who may merge.** Only a page made of the app's own runtime (the shell claim of its token); `hello.merge` tells the browser. On a page with its author's script the server drops `base` and `op_id` and the edit is a plain write, as before round 7.

**Known limits.**
- The random test (two and three people; typing, retyping, splitting, joining, deleting, undo, suggestions, a role change, one request and one reply in eight lost; 400 rounds and about 11,000 words per mix) measures 0 wrong words in plain typing and at most 0.06% in any other mix (the fixed rounds of the suite; another set of 150 rounds gave up to 0.08%, and 6,000 other rounds of plain typing left 1 piece of a word in 198,247, by cause 4 below). A second mix puts one word before every other word and checks by position that an edit lands on its own one: 0 of 22,501 at the wrong one. A third test types 22,500 words letter by letter while others correct, split and join around the caret: 2 broken in 90,000 over four seeds. In the one traced, someone's split and two joins, sent in one batch, moved text past the typed word, and the caret went with that text. A run of letters without spaces, as in Chinese or Japanese, counts as one word: when two people change the same place of such a run, both versions can stay, which doubles the run (1 in 16,000 test rounds). What is left does not need a bad connection: (1) two people undo at the same spot after the words around it changed too: a word can come back twice (up to 0.054%, more than the 0.012% measured before undo followed splits and joins); (2) an undo or redo, or a split and a join of the same place by three people, brings back a removed word or leaves a piece of a retyped one (up to 0.04%); (3) one accepts and another rejects a suggestion inside a word or right against it: the space between two words goes (up to 0.03%); (4) one person retypes a word another has half typed: the rest of it stays as a piece. Words brought back by undo, and unsent words of a person who lost the right to edit, are not counted as lost or returned.
- When a block with no text is joined away while a person who stands in it is offline, they still get the "deleted" notice; no text is involved.
- The whiteboard has its own connection code, so it does not show the "new version" message.
- Two people who begin the same word at one place get it once.
- Undo of a table delete over cells typed since gives a larger table; nothing is lost.
- In drafts a split or join works, but text typed on the older draft is not followed.
- 10,000 op ids are stored per person, page and day; only stored ids count, and a server restart starts the count again. Past it edits are still saved and merged, but not remembered: one resent after a lost reply can then insert its text twice.
- Stored ids are outside the page and member quotas. The bound is per page, so a member who writes by script to many pages can still grow the table; one busy page holds at most 600,000 rows per person.
- A replay more than 60 days later can insert twice.
- Ops without `base` (MCP, old tabs, pages with their own script) still overwrite the whole text.
- A batch that writes many different large records once is bounded only by the page's size limit.

Accepted when a randomized convergence test with two and three clients, delays, dropped replies and resends always ends with one text that contains every insertion, and an E2E journey shows two people typing in one paragraph.

## 2. Passkeys

Sign in with a fingerprint, face or security key, so members get in when an identity provider is down. A maintained WebAuthn library, pinned; no hand-written verification. RP id and origin from the app address in the configuration. Single-use challenges, short-lived; user verification required; discoverable credentials.

Adding and removing passkeys: signed-in session only (no API key, no MCP), no guests; adding also needs a recent sign-in, removing does not; name, created and last used are shown, and the person is told by notification when one is added or removed, or refused as a possible clone. Removing one ends the sessions it opened, and the list marks passkeys added from such a session. Signing in rechecks the whitelist and the disabled state and goes through the same finish path as other providers, mobile included. A passkey never creates an account. Removing a member removes their passkeys. Everything is in the audit log.

## 3. Installable web app and offline reading

Manifest, icons and a service worker for the app origin. Page content runs in a sandboxed frame with an opaque origin on another host, which a service worker cannot serve, so offline means a read-only copy kept by the app page: documents as cleaned static HTML, other kinds as their picture. Recently opened and pinned pages, with a size limit and the time of the copy shown.

Copies belong to one user and are cleared at sign-out, on a user change and when the server says access is gone. Network first and caches named by version, so a deploy never leaves old code. No push service: notifications show only while the web app is open. A setting turns offline copies off; public and guest pages are never stored.

## 4. Backup check

After each backup, and from a button for administrators, restore the newest one to a temporary folder on the server: archive readable, database integrity and foreign keys, migrations run with the current program, and every version's files present. The result, time and size are shown on the status page. A failed check, or a newest backup that is too old, alerts administrators in the web app without needing any channel. Checks the free disk space first, runs one at a time, always cleans up, and never touches live data.

## 5. Approval flow for forms

A form may have ordered steps, each with one or more approvers (any or all of them). A submission starts the flow, approvers get a notification and decide with an optional note; a refusal ends it; the submitter follows the state and is told the result. Members only: a form open to the public link cannot have steps.

Decisions live in a table only the server writes (migration 43); the response sheet mirrors the state for reading. Steps are copied at submission, so later edits to the form do not change running requests. A decision succeeds only on the step it was shown for. The owner can reassign a step whose approver left. Approvers see the answers without getting access to the whole sheet. Read keys cannot decide. There is one list of requests waiting for me and one of my requests.

## 6. Shared blocks

A document block that shows a block, or a heading's section, of another document, live. It extends the existing embed block with a source block id. It is edited at the source, with a link to it. Every reader needs their own access to the source, on public links, sites, exports, thumbnails and MCP too; otherwise the block says it cannot be shown and names nothing. The source text is not indexed under the host page. Cycles and depth are bounded. A deleted source block says so.

## 7. Left over

- The public-data warning names databases linked from a dashboard card's source, and turning on a public link through the API or MCP, or publishing a site, returns the exposed titles and needs the same confirmation.
- The page list loads in parts on the web. The API and MCP keep answering the whole list unless a limit is passed, so installed apps never lose pages silently.
- The 24 help articles that have only an English title get an English text.

### Known limits

- The browser extension's own screens are in Vietnamese only; its English help article gives those labels with their meaning.
- The public-data warning does not name a linked database whose columns are used only to filter or sort a card.
- A recent sign-in, needed to add a passkey, can come from an identity provider that is still signed in and asks nothing. Someone at an unlocked browser can therefore add one; the notification to the person is the safeguard.

## Constraints

As before: tests first, no code comments except the doc comments the project uses, Vietnamese and English for every new text, help articles for new features, no real domains, addresses or emails, agents never commit. Security review before merge for 1, 2, 3, 5 and 6. `make e2e` gains a journey for each of 1, 2, 3, 5 and 6.
