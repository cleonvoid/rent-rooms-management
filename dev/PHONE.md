# Testing on a phone or iPad

The session cookie is `Secure`, so a phone needs real HTTPS: `http://192.168.x.x:8080` signs nobody in. Caddy runs in Docker in front
of the app with its own local certificate authority (`tls internal`). Each device trusts that authority once, so no warning is clicked
through. Development only; deployment is roadmap row 8.

On the Mac itself, `http://localhost:8080` works in Chrome, Edge and Firefox. Safari drops the `Secure` cookie on plain `localhost`,
so sign-in returns to Login there; use another browser, or this HTTPS setup.

**Supported on macOS with Docker Desktop only** (tested there). On native Linux Docker, `host.docker.internal` is the bridge address,
not the computer's loopback, so Caddy can't reach the app on `127.0.0.1:8080`, and the app would see Caddy at a 172.x address
instead of `127.0.0.1`. Linux needs its own setup, not written yet.

## Every time

1. The computer and the device are on the same Wi-Fi.
2. Find the computer's Wi-Fi address: `ipconfig getifaddr en0`. Example below: `192.168.1.5`.
3. Start the app as in `AGENTS.md` (with `server.env` it listens on `127.0.0.1:8080` and trusts Caddy at `127.0.0.1`).
4. Start Caddy:

   ```sh
   export LAN_IP=192.168.1.5
   docker compose -f dev/compose.yaml up -d
   ```

5. On the device open `https://192.168.1.5`.

The address changed (another Wi-Fi, a new lease)? Set `LAN_IP` again and run step 4: Caddy issues a new certificate from the same
authority, so the devices need nothing new. Stop it with `docker compose -f dev/compose.yaml down` (never `-v`: that deletes the
authority, and every device must trust a new one).

## Once per device: trust Caddy's authority

Copy the root certificate out of the container (with Caddy running and `LAN_IP` set):

```sh
docker compose -f dev/compose.yaml cp caddy:/data/caddy/pki/authorities/local/root.crt ~/Desktop/rentrooms-dev-root.crt
```

Keep it out of the repo. Send it to the device by AirDrop, or by a cable or a cloud drive for Android.

**iPhone / iPad**
1. Open the file and choose to install the profile.
2. Settings → General → VPN & Device Management → the "Caddy Local Authority …" profile → Install.
3. Settings → General → About → Certificate Trust Settings → turn on full trust for "Caddy Local Authority …".

**Android** (menu names differ by maker)
1. Settings → Security (or Security & privacy) → More → Encryption & credentials → Install a certificate → CA certificate.
2. Accept the warning and pick the file. Use Chrome: it trusts user-installed authorities; some other apps don't.

Check: `https://192.168.1.5` opens with a padlock and no warning, and signing in lands on Home or Admin.

## When it doesn't work

- Warning page on the device: the authority isn't trusted yet (iPhone: step 3 is easy to miss), or `down -v` made a new one.
- Page doesn't load: wrong `LAN_IP`, the device is on another network (guest Wi-Fi often isolates devices), or the app isn't running.
- Sign-ins get throttled early: the app was started without `server.env`'s `TRUSTED_PROXY=127.0.0.1`, so every device shares one address limit.
- Remove the authority from a device when testing is over: delete the profile (iPhone) or the user certificate (Android).
