# Korvus Hack Scripts

This directory contains maintenance scripts for developing and verifying Korvus.

## Scripts

- [`find_exceptions.sh`](find_exceptions.sh): Queries a fresh Kubernetes cluster with `korvus all --group-by=resource -o json` and generates sorted exception JSON templates per resource type. The generated entries can be reviewed and merged into `pkg/korvus/exceptions` to prevent false positives on standard cluster components.
