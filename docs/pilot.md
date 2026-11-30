# Trying it on real pull requests

Infraglass is a beta. The question it has to answer is simple: does it change Terraform reviews
enough that a team keeps using it? This page is how to find out with your own pull requests,
in about an hour of setup and a few weeks of normal work.

## What to try

Pick a repository where pull requests change Terraform, ideally with someone who reviews them
regularly. Add the [GitHub Action](ci.md#github-actions) without gates, so it comments and never
blocks:

```yaml
      - uses: ityashag/infraglass@<commit-sha>
        with:
          plan-file: tfplan
```

Or, without CI, run it locally on the plan you're reviewing:

```bash
terraform plan -out=tfplan
infraglass serve --plan-file tfplan
```

Nothing leaves your machine or your CI runner. See [Security](security.md).

## What to note, for each pull request

- **Did it change the review?** Something caught that would have been missed, the same things
  found faster, or nothing new.
- **What was wrong or missing?** A false alarm, a missed replacement, a misread resource.
- **What mattered?** Which part, if any, you looked at: Review first, blast radius, the plan
  diff, the explorers, the comment.

After a few pull requests, ask the people reviewing them whether they'd keep it, and if not,
what would have to change.

## Sending it back

Open a [pilot feedback](https://github.com/ityashag/infraglass/issues/new?template=pilot_feedback.yml)
issue for each pull request, or one with a summary. "It didn't help" is just as useful. Anything
Infraglass got wrong is best as a
[wrong or missed result](https://github.com/ityashag/infraglass/issues/new?template=wrong_result.yml)
issue: those become new cases in the [accuracy tests](accuracy.md).

Never paste state files, plans or anything private into an issue. Describe what you saw instead.

## What happens with the answers

They decide what comes next: keep going on what helps, narrow what doesn't, or stop. The
[roadmap](roadmap.md) says the same.
