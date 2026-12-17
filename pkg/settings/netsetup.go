package settings

// NetSetup is how each network gets its address and name servers: key, the
// Wi-Fi network's name (or "wired"); value, {mode, address, router, dns}.
// A network without a row is all automatic. View: net_setup.
const NetSetup = "net.setup"

const netSetupSchema = `DROP VIEW IF EXISTS net_setup;
	CREATE VIEW net_setup AS
		SELECT key AS network,
			json_extract(value, '$.mode') AS mode,
			json_extract(value, '$.address') AS address,
			json_extract(value, '$.router') AS router,
			json_extract(value, '$.dns') AS dns,
			updated, target
		FROM settings_all WHERE ns = 'net.setup';`
