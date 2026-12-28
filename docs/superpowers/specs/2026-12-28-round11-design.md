# Round 11 (10 items)

The owner asked for all ten. Nothing here may depend on a third-party service at run time: no calendar sync, no meeting links made by us, no AI, no library loaded from outside. Notices are complete inside Artifold; push is only an extra.

Migrations: 57 item 1 (events), 58 item 2 (time off), 59 item 3 (time choices), 60 item 4 (time log), 61 item 5 (goals), 62 item 6 (daily report), 63 item 7 (decisions), 64 item 9 (reading paths), 65 item 10 (quiz). Item 8 needs none. The files exist and are registered; an item fills in its own file only.

Approaches: (a) new kinds of live page for events, goals and paths; (b) tables of their own with ordinary screens, as the glossary and reminders have. Chosen: (b), except where the content already lives in a page (7, 8, 10). A new live kind needs its own runtime, history, copy, export, public view and support in both phone apps; none of these items needs people typing together.

Shared by 1, 2, 3, 5, 6 and 9: things belong to the team or to one workspace, as glossary terms do. Workspace things are seen only by its members, administrators outside it included in "not seen". Guests see none of these screens and never appear in a list of people to choose. Someone who leaves loses access at once; what they made stays, and an administrator or the author edits it.

## 1. Team events

The calendar gets "Sự kiện mới". An event has a title, a start and an end (or whole days), a place or link typed by hand, a note, the people invited, an optional page, and an optional repeat: daily, weekly on chosen days, or monthly, until a day or for a number of times. A monthly repeat on a day the month does not have falls on its last day.

- Times are stored in UTC together with the time zone they were made in, so that a weekly 9:00 meeting stays at 9:00. One occurrence can be moved or cancelled; "this one" or "all from here" is asked. "All from here" ends the old series the day before and starts a new one: when neither the time nor the repeat changed, moved and cancelled occurrences stay as they are; when one of them changed, they are dropped, the question says so first, and the invited are told once. Answers are asked again only when time or place changed. Occurrences are computed when read, never written out; at most 500 in a range.
- Seen by the team or the chosen workspace. "Riêng tư": only the author and the invited see that it exists. Invited people must be able to see the event.
- Answers: going, not going, maybe. One notice for an invitation, one when time or place changes, one when it is cancelled; a reminder before the start (none, 10 minutes, 1 hour, 1 day) through the reminder job, once, also after the server was down, never for an event that is over.
- The linked page shows only its own title to those who can open it. Events appear in the calendar screen, in "Việc của tôi" for today and this week when the person is invited, and in the private ICS address. A link is opened only when it is http or https.

## 2. Time off

A person enters days they are away: from, to, whole or half days. There is no field for a reason. Everyone who shares the team or a workspace with them sees "Vắng" and the days on the calendar.

- Workload: working days away lower that week's limit in proportion, and spreading a card's hours is unchanged. A week without any working day has the limit 0.
- Giving a card or a document task to someone who is away on its due day, or for its whole duration, shows a warning next to the person; it never refuses. Inviting them to an event does the same.
- Only the person edits their own days; an administrator may too, which is audited and told to the person. Mondays to Fridays are working days. Team holidays: administrators keep a list, which counts as time off for everyone.

## 3. Choose a meeting time

From "Sự kiện mới": "Hỏi giờ rảnh". The author offers 2 to 20 slots and chooses the people. Each answers yes, if needed, or no for every slot, on a grid that works with the keyboard and on a phone.

- Slots during an answering person's time off or their other events are marked for that person only. The author sees that someone is away, never a private event's title.
- Answers are seen by the invited. The author picks a slot, which makes an event of item 1 with the same people, in one transaction, once; the question then closes. An open question can be closed without a choice and is closed by itself when its last slot begins, or when its author leaves and nobody who was asked may decide.
- One notice when asked, one reminder a day before the closing day for those who have not answered, one when decided (this is the event's invitation, not a second one).

## 4. Time log

On a card: "Ghi giờ" with a duration (0.25 to 24 hours), a day and an optional note, or a running clock with start and stop. One running clock a person; it lives on the server, so closing the tab does not lose it. A clock that ran over 12 hours asks for the real duration instead of writing it.

- Entries are kept in their own table, not in the card: an old tab, copy, template, export, history, public link or site never shows or loses them.
- The person sees and edits their own entries. The page owner sees entries of that board by person. Everyone else sees only their own hours: a total on a card with one assignee would give that person away. Administrators have no extra view. After a handover made by the owner the new owner sees the entries of the board (when an administrator made it, only entries written from then on, so that a handover is no way to look at past hours), the old one only their own; the dialog of the handover says so.
- Editors and assignees of an open board may log. A locked page still takes hours, since they are not content; a trashed page does not. Losing access, a deleted card or a purged page keeps the person's own entries readable, without the title, so the table does not cascade from pages; the entries go when the person is purged.
- "Giờ của tôi" by week, with CSV. Workload gets actual hours only for boards the viewer owns and for the viewer's own row.

## 5. Goals

`/goals`: goals for a quarter with an owner, a team or a workspace, and 1 to 10 key results. A key result has a start, a target and a current value: typed by hand, or taken from a sheet cell, a database sum or count, or the share of done cards on a board.

- A bound value is read with the access of the person who bound it, as dashboard cards are, and the same rules apply when that access ends: it stops and says whose it was. Binding asks first, naming the source and who will see the number. The source's title is shown only to those who can open it. Sheets and databases are read through the dashboard's `Compute`. It knows no boards today: the share of done cards is added next to it under the same rule about the binder's access, not as a second kind of dashboard card.
- Progress is (current − start) / (target − start), between 0 and 100, also for targets below the start; a target equal to the start is refused. A goal's progress is the mean of its results.
- Weekly check-in with a status (on track, at risk, off track) and a note, kept as a list. The owner gets one reminder a week when they ask for it. A daily point is stored for each result while the quarter runs, for a small line chart. Closing a quarter freezes the numbers: the last value and the line stay for the same readers even when the binder leaves later, as a record of what they had already been shown, and the question at binding says so. A number that had already stopped is not brought back by closing.

## 6. Daily report

A report has a name, people, days of the week, an hour with a time zone, and 1 to 5 questions. At that hour each person gets one notice, answers on one screen, and may change the answer until the day ends. People who are away (item 2) are not asked.

- Seen by its people and its author, nobody else. The screen shows one day with everyone's answers and who has not answered yet; no scores and no ranking.
- A late server asks once, and not at all when the day is over. Changing the questions affects the next day. A person taken out keeps nothing visible to them, and their old answers stay.
- "Tạo tài liệu" makes a private document of one day or a week for the person who asks. Answers older than a year are deleted, and the screen says so.

## 7. Decisions

A decision is a `quote` block with a new tone `decision` and optional fields: who decided, the day, a status (proposed, decided, replaced) and a link to the one that replaced it. As with document tasks, old tabs must not lose the fields, and a test proves it.

- `/decisions` lists those of every page the person can open now: search without accents, filter by status, person and page. An index table follows live changes and is rebuilt when missing. A click opens the block.
- `who` is a user id, never an e-mail. Public links and sites show the text, status and day, never the person. Markdown writes `> [!DECISION]` with a line that can be read back; MCP both ways, history, drafts, suggestions, shared blocks, copy and exports go on working. Nobody is notified.

## 8. Present a document

"Trình chiếu" in a document opens a full-screen view made from its content: a new slide at each heading of level 1 and 2 and at each divider; what does not fit goes on to the next slide instead of being cut.

- Nothing is stored; it is the live document, so an edit shows at once without losing the place. Arrow keys, space, Home, End, Esc, a tap on either side and swipes; slide number and progress; F for full screen; a presenter window with the next slide and a clock.
- Everything a reader sees works: tables, pictures, code, diagrams, formulas, embeds the reader may open. Comments, suggestions, private drafts, names on tasks and glossary marks are not shown. Folded sections are shown open. Available on public links and sites, in dark and light, and prints one slide a page.
- Reuses the existing slides runtime where it fits.

## 9. Reading paths

`/paths`: an ordered list of up to 50 pages with a name, a note and an optional note for each step. An editor assigns people or a group, with an optional day.

- The person ticks each step "Đã đọc" on the page itself from a small bar with previous and next, or in the list; a step may instead need a passed quiz (item 10). Confirmation requests that already exist on a page (read confirmations) count when the same version was confirmed.
- Being on a path gives no access. A step the reader cannot open is shown as "Bạn chưa mở được trang này" without its title, with the usual way to ask for access; the author sees who cannot open which step before assigning.
- Progress is seen by the person, the author and those named as in charge. They see what happened since the person was assigned (and, when an administrator named those in charge, since then); an older passed quiz or confirmation counts for the person and is shown to others only after the person agrees. The assignment says who sees the progress. When the author can no longer open a step, it stays for those who can, and the author sees it without its title. Others see the path without people. A page in the trash is skipped and does not hold anyone back. One notice when assigned, one a day before the day; open steps appear in "Việc của tôi" as one entry a path.

## 10. Quiz

A form gets "Chấm điểm": points a question, the right answers for one choice, several choices, number (with a tolerance) and short text (accepted spellings, letter case and extra spaces ignored), a pass mark in percent, how many tries, and what the person sees afterwards (only passed or not, the score, or the right answers too). Long text is marked by hand by those who may edit the form; until then the result is "Chờ chấm" and never passed or failed.

- **The right answers never reach a person who may not edit the form**: not in the page, live stream, history, exports, public link, API or MCP. `Private` collections reach every member who can view, so the key is **not** a live record: it has its own table and its own calls, which need the right to edit, and the server does the marking. Each way out has a test showing no key: live stream, history, drafts, search text, the index for meaning, AI, webhooks, automations, exports, offline copies, public link and sites, team templates, API and MCP. A team template never holds the key and says so. Copying the form takes the key along only for someone who may edit the source.
- The one exception is the setting that shows the right answers afterwards. It needs a limit on tries, and gives them only in that person's own result, once no try is left or the form is closed.
- Options have no ids, only their words. When a question or an option named in the key is renamed in the editor, the key follows in the same transaction; when it is gone, the key is marked stale, editors are told, and new answers wait to be marked instead of being marked wrongly.
- While marking is on, whoever may not read the key (a guest with edit rights, a read-only API key) may not change questions, options, conditions or the marking settings, since the results would give the answers away.
- Marked in the transaction that takes the answer, against the answer key of that moment, with the maximum kept next to it. Changing the key offers to mark again, with the number of answers it would change. Tries are counted on the server for members; a public visitor has no name, so a form with a limit on tries takes members only.
- Score and result go into new columns of the answer sheet with reserved keys, like the one for the state; their place is fixed when marking is switched on and later questions come after them, so that existing dashboards and automations keep their columns. The person sees only their own result. Not to be combined with form approvals in this round; the settings say so.

## Constraints

Tests first, no code comments except the doc comments the project uses, Vietnamese and English for every new text, a help article for every new feature, no real domains, addresses or e-mails, agents never commit. Every feature is in the API and as MCP tools with the same rules. `make e2e` gains a journey for each item. New screens follow `2026-12-24-ui-refresh-design.md`: existing components and icons, light and dark, phone, keyboard. The menu gets one section "Nhóm" for calendar, goals, reports, decisions, paths, workload and glossary, instead of a longer flat list. Guests keep the calendar and see no event and no time off there, in the API or in the ICS address. The installed apps must not break on anything new and need no new build.

The database has one connection: never run a query while rows or a transaction are open. Every list has a bound and says when it stopped. Everything with days or hours takes an injected clock and is tested in UTC and at +07 just after midnight. New notices use a kind the installed apps know. Every background job is safe to run twice and after a pause.

Security review: 1, 3, 4, 5, 6, 7, 9 and 10. Code review: 2 and 8.

## Order

1 and 8; 2 and 10; 3 and 7; 4 and 5; 6; 9. At most two builders at a time, and one when the machine is busy. Items 2, 7 and 8 share the document runtime and never overlap; 3, 4 and 6 need 2, and 9 needs 10. Nothing is deployed before all are in, since the migration stubs are registered at the start.
