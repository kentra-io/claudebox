# Host Network Isolation — TODO

## Problem

Docker containers on bridge networks can reach the host gateway IP by default. `--add-host` only adds a DNS entry — it doesn't control network access. Any container on a bridge network can reach host ports via the gateway IP (typically `172.17.0.1` or similar).

True port-level isolation requires iptables rules on the Docker bridge, which is OS-dependent and fragile:
- Linux: iptables rules on `docker0` or custom bridge
- macOS (Docker Desktop): Runs in a Linux VM — no direct iptables access from host
- Windows (Docker Desktop): Same VM-based isolation challenge

## Current Approach

1. **No `--add-host=host.docker.internal:host-gateway` by default** — containers can't resolve the host by name, but can still reach it by IP
2. **`expose_host_ports` config** — sets up socat forwarders inside the container for specific ports, making them available at `localhost`
3. **Socket proxy** — Docker API access is mediated through the socket proxy, preventing container escape via Docker

## What This Doesn't Prevent

- Direct TCP connections to the host gateway IP on any port
- Network scanning of the host from within a container
- Access to other services running on the host (databases, web servers, etc.)

## Potential Solutions (Not Implemented)

### 1. iptables on Custom Bridge (Linux only)
```bash
# Block all traffic from bridge to host, except allowed ports
iptables -I DOCKER-USER -i br-<network_id> -d <host_ip> -j DROP
iptables -I DOCKER-USER -i br-<network_id> -d <host_ip> -p tcp --dport <allowed_port> -j ACCEPT
```
Downsides: Linux-only, requires root on host, rules don't survive Docker network recreation.

### 2. Network Policy with Calico/Cilium
Enterprise-grade solution, overkill for local development.

### 3. Separate VM per Container
Maximum isolation but heavy resource usage.

### 4. macvlan/ipvlan Networks
Can isolate from host but adds complexity and may not work with Docker Desktop.

## Recommendation

For now, accept the limitation and document it. The socket proxy prevents the most dangerous escape vector (Docker API abuse). Host port access is a lower-severity concern for local development use cases. Revisit if Claudebox is used in multi-tenant or production environments.
