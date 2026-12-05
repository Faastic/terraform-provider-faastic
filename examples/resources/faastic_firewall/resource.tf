resource "faastic_firewall" "web" {
  name = "web"
  rules = [
    { action = "ACCEPT", protocol = "tcp", port = "80", comment = "http" },
    { action = "ACCEPT", protocol = "tcp", port = "443", comment = "https" },
    { action = "ACCEPT", protocol = "tcp", port = "22", source = "198.51.100.0/24", comment = "office ssh" },
    { action = "ACCEPT", protocol = "icmp" },
    { action = "DROP" },
  ]
}
