# dash agent notes

Read `README.md` for what this is and how it's designed, and `roadmap.md` for progress.

## How to work here

- Ed is learning Go. Default: Ed writes the code; explain, hint, and review.
- Only implement when asked. The LeetCode fetcher is delegated to the agent.
- Follow the principles and design in `README.md`. Ask before adding dependencies or new packages/folders.
- No `types/`, `utils/`, `models/` folders. Group by feature.
- Update `README.md` when a design decision changes.

## Checks

```bash
gofmt -l . && go vet ./...
```

Run the server from `apps/dash` so `.env` is found. Fetching from GitHub can take ~25s.
