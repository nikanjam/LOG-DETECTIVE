# Rotation Handling

Status: proposed

## 1. Why rotation is a correctness problem

A log collector that follows only a file name will miss rename rotation. A collector that follows only an open descriptor will miss the new file created at the old name. A collector that stores only a byte offset will skip or duplicate data after truncation. Linux makes this subtle because the name, the inode, and the open descriptor are different objects.

Verified Linux behavior:

- `rename` changes the directory entry. An open descriptor continues to refer to the same inode.
- `unlink` removes the name. If a descriptor remains open, the inode stays readable until the last descriptor closes.
- After the last link and last descriptor are gone, the inode can be freed and the inode number can be reused.

## 2. Rotation flow

```mermaid
flowchart TD
  S[Reconcile path and open identity] --> A{Path inode equals open inode?}
  A -->|yes| T{Size smaller than offset?}
  T -->|no| C[Continue reading]
  T -->|yes| TR[Handle truncation or copytruncate]
  A -->|no| R[Path now names a different file]
  R --> D[Drain old descriptor to EOF]
  D --> N[Open new path identity]
  N --> C
  A -->|path missing| U{Old descriptor still readable?}
  U -->|yes| D2[Drain renamed or unlinked inode]
  U -->|no| L[Mark source missing and record possible gap]
  D2 --> L2[Close drained identity]
```

## 3. Rename and create

This is the safer `logrotate` pattern when the writer reopens the log, typically after `SIGHUP` or an equivalent reopen signal.

Sequence:

1. Writer holds inode A at path `app.log`.
2. Rotator renames `app.log` to `app.log.1`. Inode A is unchanged. The writer may still append to inode A until it reopens.
3. Rotator or writer creates a new `app.log`, inode B.
4. Agent still holds a descriptor to inode A. It continues reading A, including lines written after the rename and before the writer reopens.
5. Reconciliation sees that `app.log` is now inode B. The agent opens B from offset 0.
6. When inode A returns EOF and a later reconciliation shows no growth, the agent closes A.

The agent must not switch to the new file and abandon unread bytes on the old inode.

If the writer never reopens, new lines continue to land in the renamed file. Following the open descriptor preserves those lines. Watching only the original path would stall.

## 4. copytruncate

`logrotate` documents `copytruncate` as: copy the original, then truncate it in place. It also documents that data can be lost between copy and truncate.

Agent behavior:

1. Detect truncation when current size is less than the durable offset, or when size drops to zero while identity is unchanged.
2. If the descriptor is still valid, read any remaining bytes only if size is still greater than or equal to the offset. After truncation, seek to 0 and read the new content.
3. Emit a `source_truncated` operational event with old offset and new size.
4. Do not assume the rotated copy is a complete substitute unless that copy is itself a configured source and fingerprint matching proves continuity.

Residual loss that the agent cannot repair:

- Lines written after the agent's last read and then removed by truncate, if the agent did not read them before truncate completed.
- A writer that opened the file without `O_APPEND` can keep its old offset after truncate. The next write can extend the file and leave a NUL-filled hole. A size check may not see a shrink. The reader must treat unexpected NUL runs after a suspected rotation as a corruption signal, emit an operational event, and avoid pretending the hole is valid log text.

Product guidance: recommend rename-and-reopen rotation. Support `copytruncate` because real hosts use it, and document it as lossy at the rotator.

## 5. Truncation that is not rotation

Operators and applications sometimes truncate a file directly. The same size-below-offset rule applies. The agent restarts at offset 0 and records the reset. Deterministic event IDs include file identity and offset, so a reset does not collide with earlier IDs from the previous generation. A generation counter increments on truncate or fingerprint reset.

## 6. Deletion

Cases:

| Case | Behavior |
|---|---|
| File unlinked, agent still holds descriptor | Drain until EOF, then close. Data still in the inode can be collected. |
| File unlinked while agent is stopped | Unread data is gone. On restart, report `source_missing_after_checkpoint` and the last checkpoint. |
| File replaced by a new inode at the same path | Drain old identity if still open, then read the new file. |
| Rotated file deleted before the agent drains it | Gap. Record it. Do not invent the missing lines. |

Holding descriptors forever is not acceptable. Drain quickly, then close.

## 7. Compressed rotated files

The agent tails live files. It does not need to decompress `.gz` archives during normal collection. If a rotation happens while the agent is down, unread live data may already have been compressed or deleted according to the host's retention. Recovery is then an operator backfill from remaining archives, not an automatic guarantee.

If later support for reading a rotated plain file is added, that file is a separate identity. It must not be matched by a glob that causes the live file and the archive to be collected twice without identity checks.

## 8. Rename across filesystems

A move across filesystems is a copy plus unlink, not a pure rename. The agent treats disappearance of the old path plus appearance of another path as two identity events. It does not assume the new path is the same log unless discovery says so.

## 9. Operational signals

Rotation handling emits agent operational events, stored and visible separately from application logs:

- `rotation_detected`
- `source_truncated`
- `source_replaced`
- `source_deleted_drained`
- `source_gap_suspected`
- `nul_hole_detected`

These events are evidence for collection incidents. They are not application errors.

## 10. Tests

Use a real writer and real `logrotate` where possible:

- `create` rotation with writer reopen.
- rename without reopen, writer still appending to the old inode.
- `copytruncate` under continuous writes.
- writer without `O_APPEND` across `copytruncate`.
- agent stopped during rotation, then started.
- inode reuse fixture: delete a file, create another, confirm fingerprint prevents offset reuse.
- agent descriptor drain after unlink, then descriptor close.
