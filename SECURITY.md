# Security Policy

## Supported Versions
Only the latest release on `main` receives security updates.

## Reporting a Vulnerability
Please report security issues privately to **james.greene@clearspanengineering.com** with reproduction details. Do not open public GitHub issues for suspected vulnerabilities.

## Security Design Notes
- Zero third-party Go runtime dependencies.
- Live `--provider` execution requires HTTPS for remote URLs (`http://` allowed only on `localhost`/`127.0.0.1`), disables 3xx redirects, enforces per-request timeouts, and caps HTTP responses at 10 MiB.
- API keys are read strictly from environment variables and never logged or written into report outputs.
- Report and baseline output files are created with `0600` permissions.
