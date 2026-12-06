# Remote access with Tailscale

CougarChat is meant to be reachable only on your home network. If you also want to use it away from home on your own phones and laptops, [Tailscale](https://tailscale.com) is a safe way to do that:

- It creates a private network between **your own devices**, wherever they are.
- Nothing is opened on your router, and CougarChat stays invisible to the rest of the internet.
- The free personal plan is enough for a household.

CougarChat doesn't need any changes for this. Tailscale runs on the server computer itself, not inside CougarChat.

## 1. Install Tailscale

1. Install Tailscale on the computer that runs CougarChat ([instructions](https://tailscale.com/download)), and sign in.
2. Install the Tailscale app on each phone and laptop that should have access, and sign in to the same Tailscale account.
   - Family members can use their own Tailscale accounts instead: share the server with them from the Tailscale admin console (**Machines → … → Share**).

Then pick the option that matches how you set up CougarChat.

## 2a. You set up HTTPS with your own name

If you followed one of the HTTPS options in the README, your name (e.g. `https://chat.example.com`) points at the server's local address. That address isn't reachable away from home, so let Tailscale carry traffic to it:

1. On the server (Linux), share its local address with your Tailscale devices. Use the server's own IP:
   ```sh
   sudo tailscale set --advertise-routes=192.168.1.50/32
   ```
2. In the [Tailscale admin console](https://login.tailscale.com/admin/machines), open the server, choose **Edit route settings**, and turn on the route.

Now `https://chat.example.com` works anywhere your devices have Tailscale turned on. It uses the same address and certificate as at home.

Phones, Macs and Windows PCs use shared routes automatically. On a Linux laptop, run `sudo tailscale set --accept-routes` once.

## 2b. You're using plain HTTP (no domain)

Tailscale can give the server an HTTPS address of its own, so you don't need DuckDNS, a domain or Caddy at all.

1. In the Tailscale admin console, open **DNS** and turn on **MagicDNS** and **HTTPS Certificates**.
2. On the server, run:
   ```sh
   sudo tailscale serve --bg 8080
   ```

CougarChat is now at `https://<server-name>.<your-tailnet>.ts.net`, with a real certificate, from any of your Tailscale devices, at home or away. Phones can add it to their home screen. This works even with `COUGARCHAT_BIND=127.0.0.1` in `.env`, because Tailscale connects to the app from the server itself.

The catch is that every device needs the Tailscale app, even at home.

## Don't use Tailscale Funnel

Tailscale has a feature called **Funnel** that publishes a service to the whole internet. Don't turn it on for CougarChat. The point is that only your own devices can reach it.
