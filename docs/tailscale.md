# Tailscale

Let users join their environment to their tailnet, so T3 Code can link environments to each other over Tailscale.
It's off by default.

## Turn it on

Enable **Tailscale** in the web admin, or set it on the environment. See
[`examples/environments/tailscale.yaml`](../examples/environments/tailscale.yaml):

```yaml
spec:
  tailscale:
    enabled: true
```

The environment restarts with a Tailscale daemon running alongside T3 Code. No cluster credentials or Tailscale
Kubernetes operator are needed.

## Sign in and link environments

1. Open T3 Code through the usual gateway, run `tailscale up` in its terminal and follow the sign-in link. The
   environment joins the tailnet as your device.
2. Make sure your tailnet has MagicDNS and HTTPS certificates enabled, and that its access rules allow traffic between
   the devices.
3. T3 Code configures Tailscale Serve and discovers its HTTPS address. Check it with:

   ```sh
   tailscale serve status
   ```

4. Link the environments in T3 Code. If an already connected client still shows the old addresses, reconnect it.

T3 Code pairing still applies over Tailscale. Keep using the gateway for `/_admin`.

## Restrict which tailnet users can join

Set the operator flag to your stable tailnet ID:

```yaml
- --tailscale-required-tailnet=T123456CNTRL
```

This applies Tailscale's
[required tailnet policy](https://tailscale.com/docs/features/tailscale-system-policies#set-a-suggested-or-required-tailnet)
to every environment with Tailscale enabled, and startup fails if the bundled daemon didn't load it.

It governs only that daemon. Users with shell access can still run other networking software, including their own
Tailscale daemon.

## Retire a device

Run `tailscale logout` in the environment before turning the feature off, or remove the device in the Tailscale admin
console. Turning the feature off alone leaves the device registered.

## How it works

- The T3 Code container runs `tailscaled` as the environment user, in userspace networking mode. The admin sidecar
  is unchanged.
- T3 Code and its child processes get `HTTPS_PROXY` pointing at the daemon's loopback proxy, for outbound links to
  other environments. Other HTTPS tools that honor the variable use the proxy too. Cluster-local addresses bypass it.
- Device state lives on the home volume, separately for each required-tailnet setting. Switching to a new required
  tailnet prompts a fresh sign-in. Switching back, or re-enabling Tailscale, can resume a previous login.
- With `--tailscale-required-tailnet`, the policy is written to `/etc/tailscale/syspolicy.json` from the
  `t3code-policy` ConfigMap.

Pinned (`spec.version`) and custom (`spec.image`) environments need an image with the Tailscale binaries and the
updated entrypoint.

See also: [Security model](security.md#tailscale) · [`T3Environment` reference](reference/t3environment.md#spectailscale)
