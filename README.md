# message-sentry

## Design

SQLite tables:

```sql
CREATE TABLE threads (
    id               TEXT    NOT NULL PRIMARY KEY,  -- unique ID for the chat
    insert_timestamp INTEGER NOT NULL DEFAULT (unixepoch())  -- Unix seconds, when the row was saved
) STRICT;

CREATE TABLE messages (
    id               TEXT    NOT NULL PRIMARY KEY,  -- unique ID for the message
    thread_id        TEXT    NOT NULL REFERENCES threads (id),
    sender_id        TEXT    NOT NULL,  -- unique ID for the sender
    sender_name      TEXT    NOT NULL,  -- name when the message was saved
    content          TEXT    NOT NULL,  -- text, or a placeholder such as "[photo]"
    sent_at          INTEGER NOT NULL,  -- Unix seconds
    insert_timestamp INTEGER NOT NULL DEFAULT (unixepoch())  -- Unix seconds, when the row was saved
) STRICT;

CREATE TABLE alerts (
    thread_id                       TEXT    NOT NULL PRIMARY KEY REFERENCES threads (id),
    oldest_missed_message_timestamp INTEGER NOT NULL,  -- Unix seconds, when the oldest unanswered message was sent
    notified_at_timestamp           INTEGER,  -- Unix seconds, when the last reminder was sent, NULL if none
    notified_count                  INTEGER NOT NULL DEFAULT 0,  -- number of reminders sent
    insert_timestamp                INTEGER NOT NULL DEFAULT (unixepoch())  -- Unix seconds, when the row was saved
) STRICT;
```

## Ideas

- Encryption of session
