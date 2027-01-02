# Acceptance runs boot a throwaway VM from a Nix-built image

The mock server in `mock/` checks the provider's requests, but several decisions rest on pfSense behaviour that was read from the REST API source and never run: the apply findings behind [ADR 0003](0003-every-write-applies-in-the-same-request.md), and the defaults pfSense fills in after a write.
Upstream pfrest tests against VirtualBox VMs it built by hand and resets from snapshots on a self-hosted runner, so there is no automated image to reuse.
Decided in [#68](https://github.com/UnstoppableMango/terraform-provider-pfsense/issues/68); the image and the run are built in [#57](https://github.com/UnstoppableMango/terraform-provider-pfsense/issues/57).

## Decision

- The **Test image** is a Nix derivation: a pfSense CE disk image with REST API package 2.8.1 (the version `nix/openapi.nix` pins) installed and a checked-in `config.xml` applied. It must give the same running configuration from the same inputs, not a byte-identical disk, and Cachix keeps the built image so runs don't repeat the install.
- An **Acceptance run** boots the Test image under QEMU/KVM on a copy-on-write overlay, runs the `test/` suite against it, and deletes the overlay at the end. Every run starts from a fresh VM, and nothing is reset or kept between runs.
- The same command runs on hades and on GitHub's `ubuntu-latest` runners, which have KVM because the repository is public.
- The credentials the run uses live in the checked-in `config.xml`. They only ever reach a VM that exists for one run, so they aren't secret, and the run needs no repository secret.
- The Acceptance run is a local `nix run` target and a CI job that runs on demand or nightly. It does not gate merges until real timings show whether it can.

## Considered options

- The Proxmox homelab, provisioned with Terraform or Pulumi: rejected. It needs hypervisor credentials and network reach from CI, and the Proxmox repos are stale (proxmox-client#4).
- One long-lived VM reset from a snapshot, as upstream does: rejected. A reset that fails leaves state behind for the next run, and the VM has to be kept running somewhere.
- A byte-reproducible image: rejected. pfSense's installer isn't reproducible, and the tests depend on the configuration, not on the bytes.
- A required check on every PR: deferred, because a pfSense boot is expected to take minutes.

## Consequences

- Building the Test image needs KVM inside the Nix build, so it builds only where the `kvm` system feature is available, which includes hades and GitHub's runners.
- The `test/` suite needs a way to target the VM instead of the mock server.
- Moving to a new pfSense or REST API version means rebuilding the Test image, alongside the one-line re-pin in `nix/openapi.nix`.
