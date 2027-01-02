# Collection covers

In **Edit collection → Edit cover**, choose up to four images. A root can
use its own saves and those of its direct sections. A section can use only
its own saves. Switch sources or load more images without losing a pick.
Select in display order, tap a preview image to put it first, or choose
**Use automatic** to clear the selection. **Done** returns to the form.
**Save** commits the changes together.

## Record contract

The public [collection record](../lexicons/is/currents/feed/collection.json)
has an optional `coverSaves` array of one to four ordered
[`com.atproto.repo.strongRef`](../lexicons/com/atproto/repo/strongRef.json)
objects. The first is primary. Each URI identifies the owner's
`is.currents.feed.save` record, including the owner's copy of a resave.
The CID identifies the **save record version at selection time**.

Currents resolves the current save by URI, as it does for parent collections.
Editing alt text or labels changes the record CID and keeps the cover in
place. If an external client replaces the image at that URI, the cover follows
the new image subject to moderation. A second save of the same bytes elsewhere
cannot take over a removed pick. The collection creates no additional
[blob reference](https://atproto.com/specs/blob) that would keep deleted
media hosted.

## Writes and indexing

The first-party `PUT /api/collection/{id}` form takes **save URI strings**.
Omit `coverSaves` to preserve the selection, send `[]` to remove the record
field, or send one to four URIs to replace it. The [appview](../appview/collection_covers.go)
checks eligibility and distinct blob CIDs, verifies the saves and relevant
section links on the PDS, and supplies the record CIDs. The [handler](../appview/records.go)
patches the current record with its CID precondition. A cover change returns
the resolved preview in `cover` for immediate display while indexing catches up.

Migration 077 adds nullable `collection.cover_saves text[]`. The
[ingestion handler](../appview/tap.go) stores ordered URIs independently of
whether the saves have arrived. Existing collections need no backfill.
The editor initializes from the collection view. Eligible custom previews
include `saveUri` and `blobCid` even for picks outside the loaded page.
`unavailableCoverCount` lets the owner clear missing picks without exposing
their media. Opening the picker needs no repository access. Saving changes
requires a current OAuth session.

## Display and fallback

[Collection preview hydration](../appview/xrpc.go) resolves all picks on a
page in one lookup, skipped for entirely automatic pages. It checks owner,
membership, pending deletion and blocked blobs, then keeps the first occurrence
of each blob. A move within the same root preserves a root pick if the save
URI stays the same. Out-of-scope picks can reappear when moved back. There
are no background record rewrites.

[`collectionView.previews`](../lexicons/is/currents/feed/defs.json) carries the
usual URLs and [moderation metadata](MODERATION.md). The optional
`customCover` flag is true only when eligible picks exist. Clients hide or
blur images per viewer preferences before laying out the remaining picks.

| Custom picks | Card and hover preview |
| --- | --- |
| 1 | Full frame |
| 2 | Equal left and right halves |
| 3 | First fills the left half, second and third stack on the right |
| 4 | Two by two, in reading order |

Never fill a partial selection with unrelated images. If all picks are hidden
by viewer preferences, leave the cover empty for that viewer. If no picks
resolve on the server or the field is absent, use the existing automatic grid
with direct saves ahead of section saves, then quality and URI order.
Autocomplete still returns at most one preview.
