# Round 10 (10 items)

The owner approved all ten. Nothing here may depend on a third-party service at run time.

Migrations: 51 item 9 (lock), 52 item 3 (reminders), 53 item 5 (document tasks), 54 item 6 (polls), 55 item 8 (glossary), 56 item 10 (scheduled link). Items 1, 2, 4 and 7 need none. The files exist and are registered; an item fills in its own file only.

## 1. Copy a page

Anyone signed in who can open a page, guests excepted, makes a copy from the page menu or the list. The copy is a new private page of that person, called "Bản sao của …", in the same workspace when they are a member of it and in no folder.

- It holds what the person can see now: the files of the current version, or the live content of a document, sheet, board, design, task board, database, form or dashboard, with its images. Internal ids are new where they must be unique in the database.
- It does not take along: shares, public link, comments, suggestions, history, versions, pins, tags of others, form answers and their files, attachments, automations, webhooks, data sources and their secrets, read confirmations, review day, lock, site membership, reminders, poll votes. The dialog names what stays behind.
- Built from a list of collections that are copied, never from a list of those left out: hidden retro notes, drafts, private collections and anything added later stay behind until someone decides. The code of a page with its own scripts gains no owner-only rights by being copied.
- Whatever the source hides from this person must not reach the copy: protected ranges keep the values the person can read and lose the protection; embeds and dashboard cards keep pointing at their source and go on checking the reader's own access. A task board copies cards with labels, checklists and dates, without assignees unless the person asks to keep them (keeping them must not send a storm of notifications: none is sent).
- Quota of the new owner applies. Also in the API and as an MCP tool.

## 2. Acting on several pages

The list gets a selection mode: a checkbox per page, shift for a range, "select all shown" (never pages that are not loaded). A bar offers: add or remove a tag, move to a folder, move in the page tree is left out, share with a person or group, pin, move to trash, and in the trash restore. At most 100 pages at a time.

- Every page goes through the existing service call with its own check. The answer says how many worked and lists the ones that did not with the reason; a page the person cannot open is never named.
- Changes that let more people in (sharing with public data, subpages that inherit) keep their confirmation, once for the whole batch with the pages listed.
- Trash asks first with the number and gives "Hoàn tác". Permanent deletion is not offered in bulk.
- One notification a person for the whole batch, never one a page.
- Works with the keyboard and on phones.

## 3. Remind me

On a page, a comment or a thread: "Nhắc tôi" with ready choices (in one hour, tomorrow morning, next Monday), or a day and time, and an optional note. At that time the person gets a notification in the inbox and as a push; it opens the page or the comment.

- Private: nobody else sees that it exists, the owner and administrators included, and the audit log does not record it.
- When the person has lost access by then, the reminder says that the page can no longer be opened, without its title. A purged page drops its reminders.
- Times are stored in UTC and picked in the browser's time zone. At most 200 open reminders a person. A server that was down sends late reminders once. List, change and delete under "Việc của tôi".

## 4. My work

A screen "Việc của tôi" (`/my-work`, in the main menu) with everything waiting for this person: open cards assigned to them, tasks in documents (item 5), review and approval requests they have to decide, pages they should confirm, review days they are in charge of, reminders. Groups: overdue, today, this week, later, without a day. Filter by kind.

- Each entry opens its source. A card or a document task can be ticked off here when the person may edit that page; the change goes through the ordinary live path. Other kinds are only opened.
- Only pages the person can open now. Counts and order leak nothing. Also in the API and as an MCP tool. Guests see only what concerns the pages they were invited to.

## 5. Tasks in documents

A `check` block may carry a person and a due day (`who`, `due`). `@` and a small button on the block set them; they show as a chip. The server keeps an index table of such blocks, updated from live changes and rebuilt when missing, so that items 4 and 7 need not read whole documents.

- Being given a task notifies that person once, as for cards; a due day notifies as for cards. The person must be able to open the page, as for mentions.
- `who` is a user id, never an e-mail or a name. Copying, templates, imports and restoring history notify nobody.
- An old tab that does not know the fields must not lose them. Markdown writes `- [ ] text (@name, 2026-12-31)` in a form it can read back; MCP both ways, history, drafts, suggestions, shared blocks, copy and paste, exports, public links and sites keep working. Public viewers and sites see the tick and the day, never the person's e-mail.

## 6. Polls in documents

The poll rides on an existing block type with an extra field, as callouts (`quote` + `tone`) and diagrams (`code` + `lang`) do, because an old tab may delete a type it does not know; an old tab shows the question and choices as text, and a test proves that it does not lose them. Choices have ids that stay the same when their text is edited.

It has a question, 2 to 10 choices, one or several answers, an optional closing time, and whether names are shown. Votes are kept in their own table, not in the document, since people who may only view vote too.

- Members and guests who can open the page vote, change or withdraw the vote until the poll closes. Public visitors and sites see the question and the choices, and results only when the author allowed it; they cannot vote.
- Results show before voting or only after voting or only after closing (author's choice), enforced by the server. In an anonymous poll nobody, author, administrator, API and audit log included, can learn who chose what through the application; the block says so. Anonymous cannot be switched off once there is a vote; the choices cannot be changed under existing votes without clearing them, after a question.
- Live update for open readers. Markdown and MCP write the question and choices. Copying the page or the block starts with no votes. History restore keeps votes that still fit.

## 7. Team calendar

A screen "Lịch" (`/calendar`): month and week, with due days of cards, date properties of databases, tasks in documents, review days and one's own reminders. Filter by kind, by page and "chỉ của tôi". A click opens the source; on phones it is a list by day.

- Only sources the person can open. A database shows a date property only when it is the one used by one of its calendar views, else the first date property. Bounded: at most 100 pages and 2,000 entries for a range, and the screen says when it stopped.
- Boards are read the way the workload screen does; measured with 100 pages, since the database has one connection.
- Read only in this round: no dragging. The existing private calendar address stays as it is.

## 8. Team glossary

Members keep terms (term, other spellings, explanation up to 500 characters, optional page) for the team or a workspace at `/glossary`. In documents the first place of a term in each block gets a dotted underline; pointing, focus or a tap shows the explanation.

- Drawn with the highlight mechanism of round 8: never written into the text. Not in code, links or headings. Whole words, longest term first, accents matter, letter case does not (unless the term is all capitals).
- Terms of a workspace are sent only to its members; never to public links, sites, guests or exports. The linked page is shown only when the reader can open it.
- The author or an administrator edits; any member adds. At most 1,000 terms a team. Each reader can switch the underlines off. API and MCP read and write.

## 9. Locking a page

The owner, or an editor when the owner allows it, locks a page: "Đã chốt". Everyone sees a bar with who locked it and when. Nobody, the owner included, changes the content until it is unlocked; the owner unlocks at any time, an editor who locked it unlocks their own lock.

- Content means: live edits, new versions, restoring versions or history, title, attachments, imports, accepting suggestions, publishing drafts, protected ranges, AI writing, MCP and API writes, automations, webhooks and forge hooks that write into it, and form answers written into a locked sheet. There is no single place all writes go through, so the rule is held in three: (a) live content role: on a locked page everyone is treated as a viewer, so what a viewer may send today (comments, reactions, votes) stays allowed and open tabs use the existing viewer mode; (b) an explicit check for writers without a person (recurring cards, form answers, forge hooks, webhooks, automations), which today pass the guards; (c) `internal/pages` for versions, restore, title and attachments. The lock is read in the same transaction as the write. A table test names every content writer of web, API, MCP and background jobs and shows each one refused, so that a new writer has to be added to it.
- Rulings: comments pinned to a part of a whiteboard, design, task board or database go on for the people who may write them on the unlocked page; votes of a whiteboard retro are content and are refused. People outside the team and public visitors see that the page is locked, not by whom. A new suggestion is content and is refused. A locked form takes no answers. A form whose answer sheet is locked says it is closed for now. When a form approval is granted after the sheet was locked, the request stays open with the reason, and nothing is lost. Background writers record the refusal in their own log; a recurring card is made after unlocking, once. Retention does not trash a locked page and its warning says why; the owner still can.
- Still allowed: viewing, comments, reactions, votes, reviews, read confirmations, sharing, pins, tags, moving in the tree, trash by the owner, copying the page.
- Open tabs become read-only at once without a reload and get their unsent changes back as a copyable text when refused; unlocking makes them editable again.
- In the audit log. Filter in the list. API and MCP.

## 10. Scheduled public link and QR code

The public link gets an optional opening time next to the expiry. Before it, visitors see a neutral screen with the time and nothing about the page (no title, preview, thumbnail or embed); at that time it opens without a job having to run, since the check is made on each request. Members see "Mở lúc …" in the share dialog.

- Holds for every public way in: page, content frame, live stream, exports, comments, forms, attachments, embeds and thumbnails. A password still applies afterwards. A site is not affected; the dialog says so when the page is on a site. An opening time after the expiry is refused.
- The opening time is enforced wherever the expiry is today, each place with its own test, and reopening keeps the confirmation about public data (`LinkReopens`).
- Setting a later opening time on an open link ends current visitors' access, like a changed password does.
- "Mã QR" in the share dialog shows the link as a QR code, to save as SVG or PNG and to print. Made by our own small encoder, or a pinned library shipped with the server; never by an outside service. The code is checked with an independent reader, not with our own.

## Constraints

Tests first, no code comments except the doc comments the project uses, Vietnamese and English for every new text, a help article for every new feature, no real domains, addresses or e-mails, agents never commit. Security review for 1, 2, 4, 6, 7, 9 and 10; code review for the rest. `make e2e` gains a journey for each item. New screens follow the look of the 2026-12-24 refresh (`2026-12-24-ui-refresh-design.md`): existing components and icons, light and dark, phone. The apps must not break on anything new; their own screens are not part of this round.
