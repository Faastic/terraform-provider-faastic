data "faastic_projects" "all" {}

output "project_names" {
  value = data.faastic_projects.all.projects[*].name
}
