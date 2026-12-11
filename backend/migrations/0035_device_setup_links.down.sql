-- 0035_device_setup_links.down.sql
--
-- Open links stop working; their app passwords stay, listed in Settings to remove by hand.

DROP TABLE device_setup_links;
