# GitHub and GitLab links

Task cards can show the state, CI result and number of approvals of a PR or MR. Artifold only reads; it writes nothing to GitHub or GitLab.

## Add an access token

1. Open **Settings** and click **GitHub and GitLab**.
2. Choose the **Service** and paste an **Access token** that can only read.
3. For your own GitLab server, enter its address too.
4. Click **Save token**.

## Link a card

Open the card and paste the link into **Paste a GitHub PR or GitLab MR link**. Everyone sees only what their own token can read.

## Move cards on merge

1. Under **Move cards when a PR/MR is merged**, choose a **Task board** and the column to move to.
2. Click **Create webhook**.
3. Paste the address and secret into your repository's webhook settings.
