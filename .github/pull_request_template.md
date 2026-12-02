## What type of PR is this?

<!-- Check all that apply -->

- [ ] 🐛 Bug fix
- [ ] ✨ Feature
- [ ] 📝 Documentation
- [ ] 🔧 Refactor
- [ ] 🚀 Performance
- [ ] ✅ Test
- [ ] 🔒 Security
- [ ] 📦 Dependency update
- [ ] 🏗️ CI/CD

## Description

<!-- A clear and concise description of what this PR does and why. -->

## Related Issues

<!--
Link any related issues. Use "Fixes #<number>" to auto-close on merge.
If there is no associated issue, write "N/A".
-->

## How Has This Been Tested?

<!--
Describe the tests you ran to verify your changes.
Provide instructions so reviewers can reproduce.
-->

- [ ] Unit tests (`./scripts/check.sh`)
- [ ] Kind integration tests
- [ ] Manual testing

## Checklist

- [ ] My PR title and commits follow [Conventional Commits](https://www.conventionalcommits.org/)
- [ ] I have not added `os/exec` or `syscall.Exec` in `internal/tools` or `internal/agent`
- [ ] I have added tests that prove my fix is effective or that my feature works
- [ ] `./scripts/check.sh` passes locally
- [ ] I have updated the documentation accordingly
