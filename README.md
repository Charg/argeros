# argeros.net

Website for argeros.net

## Development

The toolchain is a nix flake. [direnv](https://direnv.net/) loads it through `.envrc`; otherwise run
`nix develop` (or one-shot: `nix develop -c just <recipe>`).

```sh
just                # list recipes
just lint           # run every linter (what CI runs)
just install-hooks  # install the prek git hooks
just serve          # run the site on http://localhost:8080
just scene          # redraw the home page scene into assets/scene/
```

The site runs as one container image, `ghcr.io/charg/argeros` (`Dockerfile`), published from main by
`.github/workflows/publish.yaml`. Configuration: flags (`/site -help`) and, for mail, `SMTP_HOST`,
`SMTP_PORT`, `SMTP_USERNAME`, `SMTP_PASSWORD`, `MAIL_FROM`.

## Hosts

Chris and Grace sign in at `/hosts/login` with a passkey; there are no passwords and no sign-up.
To add a host, or to let one back in who has lost their passkeys, run `enroll-host` against the
site's database and send them the link it prints:

```sh
kubectl exec deploy/argeros -- /site enroll-host -data /data -base-url https://argeros.net \
  -name Grace -email grace@example.com
```

The link works once, for 24 hours, and replaces any unused link the host had. Opening it creates a
passkey on their phone or computer, signs them in, and signs out every other device they were signed
in on. To finish recovering from a lost device, remove its passkey in `/hosts/settings` (which also
signs out every device but the one you are using). Locally: `go run ./cmd/site enroll-host
-data .scratch/data -name Grace -email grace@example.com`, then open the link while `just serve`
runs. Once signed in, `/hosts/settings` lists their passkeys, adds one on another device, and
removes any but the last.

Generated from <https://github.com/Charg/template>. Pull template updates with `copier update`.
