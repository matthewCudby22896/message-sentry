# message-sentry

## Design

SQLite tables:

```sql
CREATE TABLE threads (
    id TEXT NOT NULL PRIMARY KEY  -- unique ID for the chat
) STRICT;

CREATE TABLE messages (
    id          TEXT    NOT NULL PRIMARY KEY,  -- unique ID for the message
    thread_id   TEXT    NOT NULL REFERENCES threads (id),
    sender_id   TEXT    NOT NULL,  -- unique ID for the sender
    sender_name TEXT    NOT NULL,  -- name when the message was saved
    content     TEXT    NOT NULL,  -- text, or a placeholder such as "[photo]"
    sent_at     INTEGER NOT NULL   -- Unix ms
) STRICT;
```

## Ideas

- Encryption of session
