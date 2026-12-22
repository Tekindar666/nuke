# roadmap for this project

- [x] unified heatmap handler and datashape
- [x] fetch and return from github
- [x] fetch and return from leetcode
- [x] fetch and return from opengym (locally)
- [x] cache all results
- [x] build frontend in htmx
- [x] deploy to homelab (docker + tailscale, https://tekindar.tail14cac9.ts.net:10000)
- [x] docker status sidebar (every container, name + status dot)
- [x] projects page (backlog of project ideas + agent API, agent-built in `projects/`)
- [x] split home into activity and server pages (usage bars, ports table with Docker service names)
- [x] tree page (learning roadmap as ASCII trees, agent-built in `tree/`)
- [ ] rex status on the server page (rex is a host systemd user service with only a unix socket at /run/user/1000/rex/server.sock)
- [ ] refresh cooldown should also back off after failed fetches
- [ ] share GraphQL request code between github and leetcode
- [ ] one root compose for the homelab (TEK-44)
