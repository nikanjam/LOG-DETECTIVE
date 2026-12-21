# Rotation Correctness

## Lifecycle

Each logical file source is owned by a `Manager`. A manager may hold several generations:

- one active generation for the current path
- zero or more draining generations for renamed or replaced inodes

A rotation does not close the old descriptor after one `MaxReadBytesPerCycle` read. The old generation stays open and is read on later cycles. The new generation is read independently. Each cycle reserves part of the read budget for the active generation so a large old file cannot starve the current path.

## Persistence

Each generation stores path, device, inode, fingerprint, committed offset, and state (`active`, `draining`, or `drained`). Restart restores those checkpoints. A draining generation is reopened by its saved path, or by searching the same directory for the saved device and inode.

## Terminal drain condition

A draining generation is closed only when its descriptor is at EOF and the size has not grown, and either:

- no incomplete record remains, or
- three consecutive EOF observations occur with no growth

If the inode disappears before unread bytes can be read, the generation is closed and a `generation_lost` operational event is emitted. Those bytes cannot be reconstructed.

If a rotated file ends with an incomplete line and the writer never finishes it, the Agent emits `incomplete_record_at_generation_end` and does not invent a record.

## Multiple rotations

If the file is renamed more than once before the next reconcile, the Agent scans the source directory for siblings named `basename.*` or `basename-*`. A sibling whose inode is not already tracked and not already drained is opened from the beginning as a draining generation. This is a recovery path for rename rotation. It is not a general directory collector.

## Deletion before recovery

| Case | Result |
|---|---|
| File renamed or unlinked while the descriptor is open | The descriptor remains readable until drain completes |
| File deleted after the Agent closed the drained descriptor | Already collected records stay in the buffer |
| File deleted before the Agent ever opened it | Unread records are gone; the Agent cannot reconstruct them |
| Agent stopped, then the unread rotated file is deleted | Restart reports the generation missing and emits a gap if the checkpoint cannot be reopened |

## copytruncate

If the inode is unchanged and the size falls below the saved offset, the Agent treats the file as truncated, increments the generation, and reads from offset 0. Bytes written and removed between the last successful read and the truncate are not recoverable. `copytruncate` remains a lossy rotation method.
