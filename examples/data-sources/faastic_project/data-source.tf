data "faastic_project" "default" {
  default = true
}

data "faastic_project" "by_name" {
  name = "Default"
}
