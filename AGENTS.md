# Repository instructions

- Build and test Go code with `CGO_ENABLED=0`.
- Make small, logically scoped signed commits (`git commit -S`).
- The GitLab instance (`gitlab.nexryai.me`) is protected by Cloudflare. Route
  requests to its GitLab API through `http://localhost:8081`, for example:
  `HTTPS_PROXY=http://localhost:8081 curl https://gitlab.nexryai.me/api/v4/version`.
