# Backup check

After each backup, the server restores the newest one to a temporary folder as a test, then deletes that folder. The data in use is not changed.

## See the result

Open **Administration**, click **Status** and find **Backup check**. It shows the result, when it ran, the size and how long the check took.

- **Good**: the whole backup can be read, the database is sound, the current server version can open it, and every version and attachment has its files.
- **Broken**: a full restore from this backup is not possible. The text beside it gives the reason.
- **Too old**: the daily run at 03:00 server time did not make a new backup.
- **Could not check**: there is no backup yet, the disk is too full, or the server had an error. The backup itself may be fine, and the previous result is kept.

## Check now

Choose **Check now**. You can leave the page; the result is kept.

## When there is a warning

Administrators see a warning at the top of the app pages. It goes away when a newer backup passes the check, or when a backup is made on schedule again.

1. Read the server log for the exact error.
2. Check the free disk space.
3. Keep a copy of the last good backup somewhere else, because the server only keeps the newest 14.
