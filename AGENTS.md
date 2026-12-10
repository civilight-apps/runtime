# Repository instructions

- Build and test Go code with `CGO_ENABLED=0`.
- Make small, logically scoped signed commits (`git commit -S`).
- The GitLab instance (`gitlab.nexryai.me`) is protected by Cloudflare. Use
  `http://localhost:8081/api/v4` as the GitLab API base URL, for example:
  `curl --noproxy localhost 'http://localhost:8081/api/v4/projects/civilight%2Fapp-runtime'`.
