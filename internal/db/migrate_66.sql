CREATE TABLE form_sent (
    form_id    TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    user_id    INTEGER NOT NULL,
    sent_id    TEXT NOT NULL,
    sent_sum   TEXT NOT NULL,
    request_id INTEGER REFERENCES form_requests(id) ON DELETE CASCADE,
    sent_at    INTEGER NOT NULL,
    PRIMARY KEY (form_id, user_id, sent_id)
) WITHOUT ROWID;
CREATE INDEX form_sent_at ON form_sent(sent_at);
CREATE INDEX form_sent_request ON form_sent(request_id) WHERE request_id IS NOT NULL;
