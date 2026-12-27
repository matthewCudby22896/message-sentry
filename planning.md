# Planning

## How messages and reactions arrive

### WhatsApp

#### Phase: Linking

- **When:** Once per link, when you scan the QR code. WhatsApp unlinks us if your phone goes unused for over 14 days.
- **Reactions:** Attached to each old message.
- Old chats arrive in batches, and WhatsApp decides how far back they go. We treat them as finished after a quiet minute, so a late batch can still arrive while live.

#### Phase: Catching Up

- **When:** Every start, and after a dropped connection.
- **Reactions:** Separate.
- Missed events are only sent once.

#### Phase: Live

- **When:** While running.
- **Reactions:** Separate.

### Instagram

There's no linking phase, as logging in doesn't send any messages.

#### Phase: Catching Up

- **When:** Every start. Always fetches messages sent in the last 14 days, from the main inbox only.
- **Reactions:** Attached to each message.

#### Phase: Live

- **When:** While running. After a dropped connection, missed events also arrive this way.
- **Reactions:** Separate.
- Starts by repeating everything since login, so some messages arrive twice.

## Client interface

One interface for both apps:

```go
type ChatClient interface {
	// Link makes sure we're signed in, and returns any old messages that came with it.
	Link(ctx context.Context, since time.Time) ([]types.Message, []types.Reaction, error)

	// CatchUp returns the messages and reactions missed while the program was off.
	CatchUp(ctx context.Context, since time.Time) ([]types.Message, []types.Reaction, error)

	// Connect passes on new messages and reactions, reconnecting if the connection drops. It blocks
	// until ctx is cancelled or it can't reconnect, and always returns an error.
	Connect(ctx context.Context, onMessage func(context.Context, types.Message) error, onReaction func(context.Context, types.Reaction) error) error
}
```

| | WhatsApp | Instagram |
|---|---|---|
| **`Link`** | If unlinked, shows a QR code and returns old chats sent at or after `since`. Otherwise returns nothing | Logs in if the session has expired. Returns nothing. Ignores `since` |
| **`CatchUp`** | Connects if needed, returns missed events. Ignores `since` | Fetches messages sent at or after `since` |
| **`Connect`** | Starts passing on events | Opens the live connection |

### Reactions are always separate

- If a message arrives with reactions attached, the client splits it into a `types.Message` and a `types.Reaction` for each one.
- `ReactedTo` is removed from `types.Message`.
- Clients return everyone's reactions. The service decides which ones count.

### Startup

For each app:

1. Call `Link`, then save the messages, then the reactions.
2. Call `CatchUp`, then save the messages, then the reactions.

Messages are saved first, as a reaction can only be saved if its message is. Saving the same thing twice must be safe.

WhatsApp stays connected from `Link` or `CatchUp` onwards, but only while the `ctx` it was given is alive. So pass both the program's main `ctx`, never one with a timeout.

Once every app has caught up, call `Connect` on each. If one returns an error, the program stops with that error, and is restarted from step 1.
