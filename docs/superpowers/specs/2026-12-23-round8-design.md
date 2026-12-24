# Round 8 (10 items)

The owner approved all ten. As in round 7, nothing here may depend on a third-party service at run time; libraries are allowed when pinned and shipped with the server.

Migrations: 44 item 1, 45 item 3, 46 item 4, 47 item 7, 48 item 8, 49 item 9, 50 item 10; item 2 needs none. The files exist and are registered; an item fills in its own file only.

## 1. Asking for access

A signed-in member who opens a page they cannot see gets the same screen as for a page that does not exist, now with "Xin quyền xem" and an optional note. The screen and the answer after sending are the same in both cases and name nothing (no title, no owner, no kind), so asking never tells whether the page exists. Pages in the trash behave as missing.

- The status stays 404, since offline copies and the apps drop access on it. A request for a missing page is stored too (no foreign key to `pages`), and the answers for daily limit, already asked and lately refused are the same in both cases.
- One open request per person and page, 20 new requests a day per person (missing pages count too). After a refusal the person may ask again after 7 days; until then the answer looks the same and nobody is notified.
- The owner gets a notification and decides from it, from the inbox or from the share dialog: view, edit or refuse. Approving uses the existing share path with its checks (public data and audience confirmations, audit). The person is told only about approval. A request closes by itself when the person got access another way.
- Members only: no guests, public visitors or API keys. JSON API for the apps with a signed-in session; no MCP.

## 2. Changing the owner of a page

The owner hands over a page, with or without its subpages, or several chosen pages. An administrator hands over all pages of one member to another, also for a member who was removed; the screen gives counts and never titles. The new owner is an active member, never a guest.

- Applied at once in one transaction; the old owner keeps edit rights unless they choose otherwise or are no longer a member. Signed-in session only, never an API key or MCP. Both people get a notification and both the act and the actor are in the audit log. An administrator who hands pages to themselves is no exception.
- Storage counts for the new owner. A handover that would pass their limit is refused for an owner; an administrator sees the numbers and may go on.
- Everything that acts with the owner's rights or secrets must be decided, listed in the report and tested: the owner's folder, open access requests, read confirmations, the person in charge, form files, data sources with the owner's Notion connection, automations, incoming and outgoing webhooks, dashboard sources, form flows and response sheets, sites, templates, calendar feeds, protected ranges, public links, retention warnings, workspace. Rule: a secret or a right of the old owner never goes on working for the new owner, and the reverse. What stops is named before the handover and in the notification.

## 3. Read confirmation

Someone who may edit a page asks people, groups or everyone with access to confirm that they have read it, with an optional due day. The list is fixed when the request is made and holds only members who can open the page. Readers see a bar with "Tôi đã đọc"; the asker and editors see who has and has not, and can remind (at most once a day) or export CSV. One automatic reminder on the due day.

A request belongs to the state of the page when it was made. After changes an editor may ask again, which starts a new round; earlier rounds stay readable. The bar says when the page changed after the request. A person who lost access leaves the counts and is shown as such. Confirming is for a signed-in person only, never an API key or MCP; a personal list "Cần đọc" is in the inbox.

## 4. Review day and broken links

An editor sets a person in charge and an interval (1, 3, 6 or 12 months, or a day). When the day comes, that person is notified and the page carries "Có thể đã cũ" for members, on the page and in the list, with a list filter. "Nội dung vẫn đúng" starts the next interval; an edit alone does not. When the person in charge loses access, the owner takes their place.

Broken links: a screen with links from pages I may edit to pages that are gone or in the trash, and shared blocks whose source is gone. Internal links only: the server never fetches an outside address. A target that is missing, purged or closed to the viewer has one label, "không mở được", in all three cases, so the list never tells whether a page exists. "Trong thùng rác" is said only to someone who may see that page in the trash.

## 5. More document blocks

- **Callout:** a `tone` on the existing `quote` block (changed while building: an old tab shows no text for an unknown type and could delete it), with one of four tones (note, tip, warning, danger), an icon and a text label for screen readers, not colour alone.
- **Folding section:** a heading may be marked as folding. The reader opens and closes everything up to the next heading of the same or a higher level. The first state is saved in the page; opening is only for that reader. Search, links to a heading, find and replace, comments and print open what they need.
  An old tab, which does not know the tone, must show its text and never lose or rewrite it; Markdown writes it as a quote with a marker (`> [!NOTE]`) and reads it back.
- **Code:** a `lang` on the existing code block with syntax colours, a language list and a copy button. Colours use the CSS Custom Highlight API: ranges over plain text, no extra elements in an editable block, and plain text where the browser lacks it. Tokenizers are small and our own, or a pinned library that returns tokens, never HTML.
- **Diagram and formula:** `lang` `mermaid` or `math` on a code block, so an old tab and Markdown keep showing the source. The diagram uses the parser and layout the whiteboard already has; no new library. The formula uses pinned KaTeX with MathML output only (no fonts, no HTML output), `trust` off and limits on size and expansion. A mistake shows the message and the source, never an empty block.

They must work with typing together, suggestions, drafts, history, Markdown and MCP both ways, PDF and PNG export, public links, sites, offline copies, thumbnails, English and dark mode. Libraries load only on a page that has such a block. Everything drawn from the text is untrusted: no HTML strings from text, ever.

## 6. Find and replace

In documents and sheets: find (Ctrl/Cmd+F inside the page frame), next and previous, match case, whole word, and accents ignored only for finding. Replacing always matches accents, so `ma` never changes `mã`: a match ends on a grapheme boundary, and text is compared in normalized form with places mapped back to the stored text (tests with composed and decomposed Vietnamese, `đ`, emoji). The person sees the number of places and each one with its surroundings, and can leave some out. One undo takes the whole replacement back, also when it had to be sent in several batches; when a part fails, the person is told how many places were replaced and which were not. Matches are marked with the same highlight mechanism as code colours.

Documents send ordinary edits with `base`, so text others type meanwhile survives; in suggestion mode the result is suggestions. Formats on the text stay. Sheets: this tab or all tabs, or the selection; formulas only when asked for; protected cells are left out and counted; a sheet write is refused when the cell changed since the preview. No regular expressions. People who may only read can find, not replace.

## 7. Searching attachments and comments

The text of PDF, Word, Excel, plain text, Markdown and CSV attachments, and of comments (page, attachment and live comments), is found from the ordinary search. A hit names the file or the comment and opens it there. The database keeps it apart from the page index, so public pages, sites, exports and AI features never see it.

- Files are read on the server after upload, in the background, one at a time, with limits on time, memory, output and zip expansion. PDF text is read by the pdf.js already shipped, inside the sandboxed Chrome that already renders previews (`TP_CHROME`), with no network and killed at the limit, so a hostile PDF never runs in the server process. Without Chrome, PDFs are not searched and the status page says so. No new library. A file that cannot be read is marked and not tried again. Existing files are read slowly after the deploy. Scanned PDFs have no text and are not found; the help article says so.
- A hit is shown only to someone who can open that file or comment now. Hidden, deleted and guest-restricted comments follow their own rules. Nothing leaks through counts, order or snippets.

## 8. Richer forms

- **Conditions:** a question is shown when an earlier question's answer matches (is, is not, contains, is answered; for numbers and dates also greater and less). All or any of up to five conditions. Only earlier questions, so there are no cycles. The server decides again: answers to hidden questions are dropped and hidden required questions are not asked for.
- **Pages:** a page break with a title, back and next, progress, and checks per page. A page whose questions are all hidden is skipped.
- **File question:** up to 5 files of 10 MB, with chosen kinds. Files belong to the response: they are readable by who may read that response, approvers of its request included, and by nobody else; never listed as attachments of the form. On a form open to the public link the owner must switch file questions on; then there are limits per address, per form and day, and the owner's storage. Files are always downloaded, never shown inside the app. They have their own table and folder, apart from attachments and from the search of item 7, and count in the owner's storage, the backup, the backup check and the purge of a page. A sweep deletes a file only when it is older than a day and no response row, approval request or restorable snapshot refers to it, so undo and history restore bring back a response with its files.

Old forms and forms open in an old tab go on working.

## 9. Workload

A card has an optional estimate in hours. A screen "Khối lượng" shows, over the boards the viewer can open, hours per person and week for open cards. The hours are spread over the working days from start to due day; a card with only a due day falls in that week; several assignees share evenly; done cards do not count. Cards without a day or an estimate are listed beside it, not guessed.

Each person has weekly hours (40 when not set; set by that person or an administrator). Over the limit is marked with text, not colour alone. A click on a cell gives the cards. People and boards can be filtered. Sums are over boards the viewer can open, and the screen says so. Also in the API and MCP `tasks_read`/`tasks_write` (estimate).

## 10. Signed-in devices

`/settings/devices` lists the person's sessions: browser or app and system, sign-in day, last use (written at most every 10 minutes), sign-in method, and which one is this. End one, or all others. Ending a session works at once for the app, for open live streams and content tokens within their existing short life; it also removes the push token of that device when known. Ending sessions leaves API keys alone and says so, with a link to them.

A sign-in from a browser or app not seen before for this person notifies their other devices. "Seen before" is a random cookie kept for a year, stored as a hash; the network address is stored shortened (/24, /48) and only shown to that person. The list uses its own ids and never shows the token or its hash. A push token is linked to the session that registered it; tokens from before stay unlinked. Only a signed-in session may list or end sessions, never an API key. An administrator can end all sessions of a member, without seeing the list. Both are in the audit log. Existing sessions stay valid and show "không rõ".

## Constraints

Tests first, no code comments except the doc comments the project uses, Vietnamese and English for every new text, a help article for every new feature, no real domains, addresses or emails, agents never commit. Security review before merge for 1, 2, 7, 8 and 10, and for the drawing part of 5. `make e2e` gains a journey for each item. The apps get the new notification kinds and must not break on anything new; their own screens are not part of this round unless listed above.

## Known limits

- **6 Find and replace:** a very large replacement that reaches the server before someone's edit on the older text can bring back a deleted word or move one (10 of 60 random documents of 700 words); none was lost or doubled. With about 6,000 matches in one block the page can stop for some seconds. Dates and rounded numbers in sheets are never replaced, and a row someone just changed is left out and counted.
- **7 Search in files:** scanned PDFs have no text. Search by meaning and "Hỏi" go on reading page and live comments as before; attachment text and attachment comments never reach them.
- **5 Document blocks:** only flowcharts, sequence, entity and class diagrams are drawn. Offline copies show the source of diagrams and formulas.
- **10 Devices:** after the upgrade each member gets one "new device" notice at the next sign-in. Files of a page already open can load for as long as a content token lives (15 minutes by default).
- **3 Read confirmation:** one new round per page and day, up to three when the page changed, so a request sent to the wrong people is corrected the next day or after an edit. A request to far more than 256 people may lose some phone pushes; notices in the app are complete.
- **8 Forms:** visitors of public forms may send 20 files a day per form and address and 60 over all forms, so a shared office network can reach the limit. Four addresses that send very slowly can hold all visitor upload slots for some minutes.
- **2 Owner:** the new owner is told, not asked. A member can so fill a colleague's storage limit; the colleague can trash the pages or lower the old owner's role.
