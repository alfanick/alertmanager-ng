# Reporting security problems

Use [GitHub private vulnerability reporting](https://github.com/alfanick/alertmanager-ng/security/advisories/new) for suspected vulnerabilities in the distribution, delivery code or build system. Include the NG version, upstream version, deployment topology and a minimal reproduction with synthetic data. Remove credentials, acknowledgement URLs, receipts, addresses, alert payloads and storage files. Please allow time for a coordinated fix before public disclosure.

The latest stable NG release receives fixes. Verify its [signatures](ng/verification.md) before deployment. Restrict the full Alertmanager HTTP interface to trusted clients. Protect the storage directory and any proxy logs like credentials. Use HTTPS for private acknowledgement links and restrict recovery tokens to operators.

If the issue also reproduces in unmodified upstream Alertmanager, follow the [upstream reporting process](https://github.com/prometheus/alertmanager/security/policy).
