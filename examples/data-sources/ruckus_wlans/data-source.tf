data "ruckus_zone" "hq" {
  name = "HQ"
}

data "ruckus_wlans" "hq" {
  zone_id = data.ruckus_zone.hq.id
}

output "hq_ssids" {
  value = [for w in data.ruckus_wlans.hq.wlans : w.ssid]
}
