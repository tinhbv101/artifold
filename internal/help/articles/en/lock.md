# Lock a page

Lock a page when its content is finished and should not change, such as a published procedure or last month's figures. The page carries **Locked**, with who locked it and when.

## Lock and unlock

1. Open the page, click **More actions** and choose **Lock the page**.
2. Click **Lock the page** in the dialog.

Click **Unlock** at the top of the page when you need to edit it again. People who have the page open see the change at once, without a reload.

- The owner can lock and unlock at any time.
- Editors can lock only when the owner ticks **People who can edit the page may lock it too** in the same dialog. They can undo only their own lock.
- When the page changes owner, it stays locked without the name of who locked it, and from then on only the new owner can unlock it. Locking by editors is switched off again.

## What stops

Nobody can change the content, the owner included:

- Editing on the page, renaming, uploading a version, restoring a version or history, importing, adding or deleting attachments.
- Sending or accepting suggestions, and publishing a draft into a document. Your private draft stays and you can go on with it.
- The API, MCP, automations and webhooks. The logs of automations and webhooks say that the page is locked.
- Links to code repositories: when a pull request is merged while the task board is locked, its card is not moved, not even after unlocking, and the page does not tell you. Move the card yourself once the board is unlocked.
- Recurring tasks: the next card is made once, after the page is unlocked.

If you were editing when the page got locked, what was not sent yet appears in a dialog for you to copy.

## What still works

Viewing, comments, reactions, reviews, read confirmations, sharing, pins, tags, moving to a folder and copying. A copy is not locked. Comments attached to a part of a whiteboard, design, task board or database can still be written, answered, closed and deleted by the people who can write them on an open page. The text of a sent comment cannot be changed. Votes in a whiteboard retro are content, so they wait until the page is unlocked.

The owner can still move the page to the trash. A page restored from the trash is still locked. A locked page does not go to the trash on its own for not being edited.

## Forms

A locked form takes no answers. While the answer sheet is locked, the form says that it is closed for now. An approval request that has to write into that sheet stays open: approve it again once the sheet is unlocked.

## Find locked pages

Tick **Locked** in the filters of the page list.
