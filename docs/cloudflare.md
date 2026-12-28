# Putting Together on the internet with a Cloudflare Tunnel

Why: a non-technical controller needs a normal web address and a password, and you do not want to open a router port.
A Cloudflare Tunnel is free (you need a domain on Cloudflare). Tailscale also works for your own devices; see `docs/installation.md`.

Together's container listens on port 8080. `docker-compose.yml` publishes it on **127.0.0.1:8099** only (loopback), so it is never reachable
directly from your network. The tunnel is the only way in.

## A. Find out where `cloudflared` runs

```bash
systemctl status cloudflared --no-pager 2>&1 | head -5
docker ps --format 'table {{.Names}}\t{{.Image}}\t{{.Networks}}'
```
* `active (running)` and no `cloudflare/cloudflared` container: it runs **on the host** -> **Case 1**.
* A container whose image contains `cloudflared`: it runs **in Docker** -> **Case 2**. Note the network name (last column).

## B. Add a route

Cloudflare dashboard -> Zero Trust -> Networks -> Tunnels -> your tunnel -> Edit -> **Published application routes -> Add**.
Service type **HTTP**; subdomain e.g. `together`; your domain. URL:

| Case 1 (cloudflared on the host) | Case 2 (cloudflared in Docker) |
|---|---|
| `localhost:8099` | `together-server:8080` (needs step C) |

Cloudflare creates the DNS record itself.

## C. Case 2 only: put both containers on one Docker network

With the cloudflared network name as `NET`, change `docker-compose.yml` so the service also joins it:

```yaml
services:
  together-server:
    networks: [default, tunnel]
networks:
  tunnel:
    external: true
    name: NET
```
Then `docker compose up -d`. Leave the `ports:` line as it is.

## D. Check from outside your house
On a phone with Wi-Fi off, open your address: you should see the sign-in box with **Try the demo**.

## Notes
* Protection is the password, a limit of 5 tries per 15 minutes per visitor, and the audit log.
  Cloudflare Access (free, up to 50 users) can add an emailed code in front of the dashboard, but `/api/agent/` must then bypass it, or the PCs and phones can't connect.
* `TOGETHER_TRUST_CF_IP=1` (set in `docker-compose.yml`) makes the login limit count each visitor separately. **Only keep it on if the tunnel is the only way to reach the port**; otherwise anyone could fake the header.
* Cloudflare's free plan limits one request to 100 MB. Together's uploads are far smaller.
* Do not use "quick tunnels" (`trycloudflare.com`); their address changes.
