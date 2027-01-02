# message-sentry

## Design

SQLite tables:

```sql
CREATE TABLE threads (
    id               TEXT    NOT NULL PRIMARY KEY,  -- UUID derived from app and app_thread_id
    app              TEXT    NOT NULL,  -- app the chat is from, such as "Instagram"
    app_thread_id    TEXT    NOT NULL,  -- the app's own ID for the chat
    insert_timestamp INTEGER NOT NULL DEFAULT (unixepoch())  -- Unix seconds, when the row was saved
) STRICT;

CREATE TABLE messages (
    app              TEXT    NOT NULL,
    id               TEXT    NOT NULL,  -- ID for the message, unique within the app
    thread_id        TEXT    NOT NULL,
    sender_id        TEXT    NOT NULL,  -- unique ID for the sender, "me" for the user
    sender_name      TEXT    NOT NULL,  -- name when the message was saved
    content          TEXT    NOT NULL,  -- text, or a placeholder such as "[photo]"
    sent_at          INTEGER NOT NULL,  -- Unix seconds
    reacted_to       INTEGER NOT NULL DEFAULT 0,  -- 1 if the user has reacted to it, 0 otherwise
    insert_timestamp INTEGER NOT NULL DEFAULT (unixepoch()),  -- Unix seconds, when the row was saved
    PRIMARY KEY (app, id),
    FOREIGN KEY (thread_id) REFERENCES threads (id)
) STRICT;

CREATE INDEX messages_by_thread ON messages (thread_id, sent_at);

CREATE TABLE alerts (
    thread_id                TEXT    NOT NULL PRIMARY KEY,
    missed_message_timestamp INTEGER NOT NULL,  -- Unix seconds, when the oldest unanswered message was sent
    last_reminder_timestamp  INTEGER,  -- Unix seconds, when the last reminder was sent, NULL if none
    next_reminder_timestamp  INTEGER NOT NULL,  -- Unix seconds, when the next reminder is due
    notified_count           INTEGER NOT NULL DEFAULT 0,  -- number of reminders sent
    insert_timestamp         INTEGER NOT NULL DEFAULT (unixepoch()),  -- Unix seconds, when the row was saved
    FOREIGN KEY (thread_id) REFERENCES threads (id)
) STRICT;
```

## Ideas

- Encryption of session
