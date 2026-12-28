# API (v0.1)

Admin API (cookie session, JSON, mutating calls need header `X-Together: 1`):
`POST /api/auth/login|logout`, `GET /api/auth/me`, `GET /api/devices`, `POST /api/devices/<id>/lock {"mode":"once"}` or
`{"mode":"hold","minutes":30|null}`, `POST /api/devices/<id>/unlock`, `PUT /api/devices/<id>/browsers {"mode":"allow_only","allowed":["chrome"],"grace_seconds":10}`,
`POST /api/devices/<id>/admin-window {"minutes":1..240}`, `POST /api/devices/<id>/admin-window/end`, `POST /api/devices/<id>/live-view {"minutes":1..240}` (returns `live_view_url` for the controller only), `POST /api/devices/<id>/live-view/end`, `GET /api/auth/info` (is a username needed?), `DELETE /api/devices/<id>`, `POST /api/enrollment-codes`, `GET /api/audit?device_id=`, `GET /api/browsers`.

Agent API (device token as `Authorization: Bearer`):
`POST /api/agent/enroll {code,name,hostname,managed_users[],agent_version}` -> `{device_id, token, sync_interval, policy}`
`POST /api/agent/sync {applied_policy_version, handled_lock_seq, recovery_active, events[], ...}` -> `{server_time, sync_interval, policy}`

Policy (desired state; the server bumps `version` on every change):
```json
{"version": 7, "admin_window": {"until": null}, "lock": {"hold": true, "until": "2026-12-20T20:00:00Z"}, "lock_now_seq": 3,
 "browsers": {"mode": "allow_only", "allowed": ["chrome"]}, "grace_seconds": 10}
```
`lock_now_seq` increases for every "Lock now"; the agent locks once per new number and reports `handled_lock_seq`.
Browser keys come from `server/together_server/browsers.json` (kept identical to the agent's copy by a test).

## v0.4 additions (Android)
Enroll with `"kind": "android"`. Controller (cookie + `X-Together`): `PUT /api/devices/<id>/screenshots {interval_minutes: 0|1..60}`,
`GET /api/devices/<id>/screenshots?limit&before`, `GET /api/screenshots/<id>.jpg`, `DELETE /api/devices/<id>/screenshots`,
`GET /api/devices/<id>/live-frame` (404 unless live view is open and a frame is under 20 s old).
Device (Bearer token): `POST /api/agent/screenshot` (raw JPEG, headers `X-Taken-At`, `X-App-Label`), `POST /api/agent/live-frame` (409 unless live view is active).
