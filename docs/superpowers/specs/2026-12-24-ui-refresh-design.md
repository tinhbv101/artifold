# UI refresh

Goal: a modern app that is easy to use. The main problem found in the review: every control is shown at once.

## Look
- Neutral white and grey surfaces, clay accent and logo kept, sans-serif everywhere, tabular numbers.
- All colours stay in the variable blocks of `internal/web/tailwind.css` and `internal/runtimes/tokens.css`; going back to the paper palette is an edit of those two blocks.
- Content runtimes for published pages (`docs@1`, `slides@1`, `site.css`) keep their own look.

## Shell
- From 1024 px: a left sidebar that folds to icons; the choice is kept per browser and applied before first paint.
- Below 1024 px: a top bar, a bottom bar (Home, Activity, New, Approvals, Menu) and the same sidebar as a drawer.
- One page tree, in the sidebar. The document stays the scroller.
- URLs do not change.

| Old place | New place |
|---|---|
| Pages | Sidebar, Home |
| Bell, Approvals, Workload, Sites | Sidebar |
| Settings | Sidebar foot; its pages share one side menu: general, AI, GitHub/GitLab, webhooks, automations, passkeys, devices, hand over, broken links |
| Members, Status, Channels, Audit, Groups, Workspaces, Guests, Storage | Sidebar foot, Administration (admins); one side menu |
| Help, theme, download all pages, sign out | Account menu |
| Guest accounts | Home, Activity, Help and account only |

## Home and new page
- One search box and one Filter button with an Apply button inside; active filters show as removable chips.
- Pinned and recently opened pages first. Templates grouped by kind with a filter.

## Page view
- One header row, content fills the window. Comments, files, review and tags are in a side panel; links with a fragment open it. On phones they stay below the page.
- Times are shown in the viewer's time zone; without script they are UTC and say so.

## Editors
- Icon buttons keep their old label as the accessible name and tooltip. Rare actions go in a menu.

## Settings and administration
- Forms show only the fields that matter for the choice made. The audit log reads as sentences.
