# Status, audit log and backups

## Check the server

Open **Administration** and click **Status**. It shows the database size, free disk space, **Background jobs**, **Backups**, **Most viewed pages** and **Recent server errors**.

Act early when the disk is nearly full or a job keeps failing.

**Search in attachments** shows how many files are read, waiting or unreadable. PDFs are read only when Chrome is there; until then they wait and are read later.

The server test-restores the newest backup by itself; see the article on the backup check.

## Search the log

1. Click your avatar and choose **Audit log**.
2. Pick a person, action, page or dates, then click **Filter**.

The log records creating, deleting and sharing pages, turning on public links and administrator actions. Entries are kept for 365 days.

## Server settings

Sign-in, email, off-site backups, alerts and custom domains are set with environment variables. See the deployment guide `docs/deploy.md` in the source code.
