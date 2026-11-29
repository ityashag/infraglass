# Reviewing plans

Open a saved plan to see what it will do before you apply it:

```bash
terraform plan -out=tfplan
infraglass serve --plan-file tfplan
```

Or use the JSON directly: `terraform show -json tfplan > plan.json` and
`infraglass serve --plan plan.json`.

## Reading the picture

Every resource carries its planned action:

| Mark | Action |
|---|---|
| green `+` | create |
| amber `~` | update in place |
| orange `±` | replace (destroy and create) |
| red `−` | delete |
| blue `↻` | read (a data source) |

The sidebar's **Plan** card counts each action. Click one to show only those resources. Values
Terraform can't know yet appear as `(known after apply)`.

## What changes, attribute by attribute

For each update and replace, the **Overview** tab lists every changed attribute with its old value
struck through and its new value beside it. Attributes that force the replacement are marked
**forces replacement**, so you can see at once why a resource will be recreated.

Infraglass compares the real values, so a changed secret shows up as a change, but the value
itself stays hidden as `(sensitive)`. When a whole object becomes unknown, it's shown as one
change, the way `terraform plan` shows it.

## Sharing a review

Post a summary on the pull request, or attach a full interactive copy:

```bash
infraglass export --dir . --plan-file tfplan --format markdown > plan.md
infraglass export --dir . --plan-file tfplan -o plan.html
```

See [Reports and CI](reports-and-ci.md) for a ready-made GitHub Actions workflow.
