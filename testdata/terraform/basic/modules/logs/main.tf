variable "name" {
  type = string
}

resource "terraform_data" "group" {
  input = {
    arn = "arn:aws:logs:us-east-1:123456789012:log-group:/aws/lambda/${var.name}"
  }
}

output "arn" {
  value = terraform_data.group.output.arn
}
