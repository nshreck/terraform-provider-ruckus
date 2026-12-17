data "ruckus_zone" "hq" {
  name = "HQ"
}

data "ruckus_wlan_groups" "hq" {
  zone_id = data.ruckus_zone.hq.id
}
