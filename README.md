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

Generated from <https://github.com/Charg/template>. Pull template updates with `copier update`.
