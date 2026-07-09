# Issue tracker: GitHub

Issues and PRDs for this repo live in GitHub Issues at `tigorlazuardi/herdr-sheepdog`. Use the `gh` CLI for all operations and pass `--repo tigorlazuardi/herdr-sheepdog` when remote inference is unavailable.

## Conventions

- Create: `gh issue create --repo tigorlazuardi/herdr-sheepdog --title "..." --body-file <path>`.
- Read: `gh issue view <number> --repo tigorlazuardi/herdr-sheepdog --comments`.
- List: `gh issue list --repo tigorlazuardi/herdr-sheepdog --state open --json number,title,body,labels,comments`.
- Comment: `gh issue comment <number> --repo tigorlazuardi/herdr-sheepdog --body "..."`.
- Label: `gh issue edit <number> --repo tigorlazuardi/herdr-sheepdog --add-label "..."`.
- Close: `gh issue close <number> --repo tigorlazuardi/herdr-sheepdog --comment "..."`.

## Pull requests as a triage surface

**PRs as a request surface: no.** External pull requests are not pulled into the issue triage queue.

## Publishing

When a skill says “publish to the issue tracker,” create a GitHub issue in `tigorlazuardi/herdr-sheepdog`.
