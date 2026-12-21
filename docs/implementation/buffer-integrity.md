# Buffer Integrity

The local buffer fails closed.

## Record checks

Each record has a magic value, length, CRC32C, and JSON payload. Recovery and reads reject:

- bad segment headers
- invalid record lengths
- CRC mismatches
- sequence reuse or non-contiguous sequences
- missing segment files for undelivered catalog rows
- catalog or file gaps in an undelivered range

A torn tail, meaning an incomplete record at EOF with no later bytes, may be truncated back to the last valid record. A CRC failure followed by later bytes is treated as middle corruption. The file is preserved and is not truncated.

## Delivery rule

`ReadRange` and `MarkDelivered` require every sequence in the requested undelivered range. If a corrupt or missing segment intersects that range:

- delivery stops
- the buffer is marked corrupt
- `delivered_through` does not advance
- later segments are not acknowledged

A successful process start is not treated as successful recovery. Health reports `agent_buffer_corrupt` and collection is not guaranteed.

## Durability

- Segment files are fsynced on sync and seal.
- The buffer directory is fsynced after segment creation and after delivered-segment deletion.
- SQLite uses WAL and `synchronous=FULL`.
- Checkpoints are written only after buffer sync.

## Crash windows

| Crash point | Recovery behavior |
|---|---|
| After read, before append | Checkpoint unchanged; records are reread |
| After append, before sync | Unsynced tail may be absent; checkpoint unchanged; records are reread |
| After sync, before checkpoint | Records are durable; restart may reread and produce duplicate event IDs |
| During ACK | Inflight batch is retried; backend duplicate handling is by event ID and batch ID |
| During delivered cleanup | Undelivered segments are retained; a delivered segment may be deleted again if already acknowledged |

Exactly-once delivery is not claimed. The contract is at-least-once with deterministic event IDs.
