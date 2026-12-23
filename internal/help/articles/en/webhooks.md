# Webhooks

Connect Artifold to other systems. Open **Settings** and click **Manage webhooks and calendar**.

## Receive data from outside

1. Under **Incoming webhooks**, choose a sheet or task board as the **Target page**.
2. Match the columns or card fields to fields in the JSON, for example `A = order.id`.
3. Click **Create an incoming webhook** and copy the address right away; it is shown only once.
4. Have the other system send a POST with up to 64 KB of JSON to that address.

Anyone with the address can write to the page. If it leaks, click **Rotate URL**.

## Send events out

1. Under **Outgoing webhook**, enter the **Receiver URL (https)**.
2. Choose a page or a workspace, then tick the events.
3. Click **Create an outgoing webhook** and copy the signing secret.

Each request is signed so that the receiver can check it. It only holds ids, titles and paths. Click **Audit log** next to a webhook to see its deliveries.

## Claude and API keys

You can create webhooks and rotate addresses only while signed in on the web. Claude and API keys can only list, resume and delete them.
