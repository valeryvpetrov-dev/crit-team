# Screenshot pairs

Enable a trusted executable that can supply real images for the requested revisions. Crit starts it without a shell in an empty temporary directory. The executable runs with your permissions. It receives revision IDs and chapter locations. The provider chooses where to look for matching images.

```sh
crit-team plugins enable visual-diff /absolute/path/to/screenshot-provider
crit-team plugins disable visual-diff
```

When building a fresh local guide, Crit sends one UTF-8 JSON object on standard input. Only chapters with visible hunks are included. This example shortens the hashes.

```json
{
  "version": 1,
  "id": "request-id",
  "operation": "visual.compare",
  "data": {
    "base": "base-sha",
    "head": "head-sha",
    "scope_fingerprint": "scope-digest",
    "chapters": [
      {"id":"chapter-1","hunk_refs":[{"file_path":"hours.py","old_start":1}]}
    ]
  }
}
```

Write a single JSON object to standard output. Echo the request ID and use the exact chapter IDs. Omit a chapter if either image is missing or its revision is unknown. A working tree may have an empty head. The scope fingerprint covers hunk positions only. Return an empty `chapters` array if no pair can be verified.

```json
{
  "version": 1,
  "id": "request-id",
  "data": {
    "chapters": [
      {
        "id": "chapter-1",
        "comparison": {"before":"Sunday closing time is 14:00","after":"Sunday closing time is 16:00"},
        "screenshots": {
          "before": "data:image/png;base64,<encoded-before-image>",
          "after": "data:image/png;base64,<encoded-after-image>",
          "focus": [10, 20, 50, 30]
        }
      }
    ]
  }
}
```

Replace the placeholders with base64-encoded PNG or JPEG files and use the matching MIME type. Each image may contain up to 16 million pixels. The optional focus rectangle gives left, top, width and height in percentages of the image. Check images for sensitive content before returning them. Crit saves the pairs with the Story.

The provider has 50 seconds and an 8 MiB stdout limit. Crit also limits the extension request and response to 8 MiB each, including the rest of the Story. A failed or invalid response leaves the last valid guide intact.
