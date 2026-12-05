package demo

// The made-up company the demo data describes. Nothing here refers to a real organisation or person; addresses use
// the reserved .example domain, so nothing can ever be mailed.

const (
	companyName = "Harborline Logistics"
	domain      = "harborline.example"
	timezone    = "America/New_York"
)

var firstNames = []string{"Aisha", "Alex", "Amara", "Andre", "Anika", "Arjun", "Ben", "Bianca", "Carlos", "Chen", "Chloe", "Daniel", "Daria", "Diego", "Elena", "Emeka", "Farah", "Felix", "Grace", "Hana", "Hugo", "Imani", "Isaac", "Ivana", "Jamal", "Jia", "Jonas", "Kai", "Kavya", "Kofi", "Lara", "Leo", "Lina", "Mateo", "Maya", "Mei", "Milan", "Nadia", "Nia", "Noah", "Olga", "Omar", "Paula", "Pedro", "Quinn", "Rafael", "Rania", "Ravi", "Rosa", "Sana", "Santiago", "Sofia", "Tariq", "Tessa", "Theo", "Uma", "Victor", "Wei", "Yara", "Yusuf", "Zoe"}

var lastNames = []string{"Abara", "Almeida", "Bauer", "Becker", "Brennan", "Castillo", "Chaudhry", "Costa", "Dimitrov", "Dubois", "Eriksen", "Farouk", "Fischer", "Flores", "Garcia", "Haddad", "Hansen", "Hoang", "Ibrahim", "Ivanov", "Jensen", "Kamara", "Kapoor", "Kim", "Kowalski", "Larsen", "Lim", "Lopez", "Marin", "Mbeki", "Mehta", "Moreau", "Nakamura", "Nguyen", "Novak", "Obi", "Ortiz", "Park", "Pereira", "Petrov", "Quintero", "Rahman", "Reyes", "Rossi", "Saito", "Santos", "Sharma", "Silva", "Sorensen", "Tanaka", "Torres", "Usman", "Varga", "Vasquez", "Walsh", "Weber", "Yilmaz", "Zhang"}

var offices = []string{"Boston HQ", "Chicago", "Dallas warehouse", "Reno warehouse", "Remote"}

// Team names. The first is the service desk that bootstrap creates.
const (
	desk  = "Service Desk"
	netT  = "Network"
	infra = "Infrastructure"
	apps  = "Business Applications"
	sec   = "Security"
	work  = "Workplace"
)

// teamSize is how many people work in each team, the lead included.
var teams = []struct {
	name string
	size int
}{{desk, 7}, {netT, 3}, {infra, 4}, {apps, 4}, {sec, 3}, {work, 2}}

type ciSpec struct {
	class, name, team, status string
	attrs                     map[string]any
	on                        []string // what it depends on
}

var configItems = []ciSpec{
	{class: "database", name: "orders-db", team: infra, attrs: map[string]any{"engine": "PostgreSQL 16", "env": "production"}, on: []string{"db-01"}},
	{class: "database", name: "wms-db", team: infra, attrs: map[string]any{"engine": "SQL Server 2022", "env": "production"}, on: []string{"db-02"}},
	{class: "database", name: "payroll-db", team: infra, attrs: map[string]any{"engine": "SQL Server 2022", "env": "production"}, on: []string{"db-02"}},
	{class: "database", name: "crm-db", team: infra, attrs: map[string]any{"engine": "PostgreSQL 15", "env": "production"}, on: []string{"db-01"}},
	{class: "server", name: "db-01", team: infra, attrs: map[string]any{"os": "Ubuntu 24.04", "location": "Boston HQ", "cpu": 32}, on: []string{"bos-core-sw-01"}},
	{class: "server", name: "db-02", team: infra, attrs: map[string]any{"os": "Windows Server 2022", "location": "Boston HQ", "cpu": 24}, on: []string{"bos-core-sw-01"}},
	{class: "server", name: "app-01", team: infra, attrs: map[string]any{"os": "Ubuntu 24.04", "location": "Boston HQ"}, on: []string{"bos-core-sw-01"}},
	{class: "server", name: "app-02", team: infra, attrs: map[string]any{"os": "Ubuntu 24.04", "location": "Boston HQ"}, on: []string{"bos-core-sw-01"}},
	{class: "server", name: "app-03", team: infra, attrs: map[string]any{"os": "Windows Server 2022", "location": "Boston HQ"}, on: []string{"bos-core-sw-01"}},
	{class: "server", name: "file-01", team: infra, attrs: map[string]any{"os": "Windows Server 2022", "location": "Boston HQ"}, on: []string{"bos-core-sw-01"}},
	{class: "network", name: "bos-core-sw-01", team: netT, attrs: map[string]any{"role": "core switch", "location": "Boston HQ"}},
	{class: "network", name: "bos-fw-01", team: netT, attrs: map[string]any{"role": "firewall", "location": "Boston HQ"}},
	{class: "network", name: "chi-fw-01", team: netT, attrs: map[string]any{"role": "firewall", "location": "Chicago"}},
	{class: "network", name: "dal-wifi-ctl", team: netT, attrs: map[string]any{"role": "wireless controller", "location": "Dallas warehouse"}},
	{class: "network", name: "rno-wifi-ctl", team: netT, status: "maintenance", attrs: map[string]any{"role": "wireless controller", "location": "Reno warehouse"}},
	{class: "network", name: "vpn-gw-01", team: netT, attrs: map[string]any{"role": "VPN gateway"}, on: []string{"bos-fw-01", "sso"}},
	{class: "application", name: "sso", team: sec, attrs: map[string]any{"tier": 1}, on: []string{"app-02"}},
	{class: "application", name: "order-web", team: apps, attrs: map[string]any{"tier": 1, "env": "production"}, on: []string{"order-api"}},
	{class: "application", name: "order-api", team: apps, attrs: map[string]any{"tier": 1, "env": "production"}, on: []string{"orders-db", "app-01", "sso"}},
	{class: "application", name: "wms-app", team: apps, attrs: map[string]any{"tier": 1}, on: []string{"wms-db", "app-03"}},
	{class: "application", name: "payroll-app", team: apps, attrs: map[string]any{"tier": 2}, on: []string{"payroll-db", "app-03", "sso"}},
	{class: "application", name: "crm", team: apps, attrs: map[string]any{"tier": 2}, on: []string{"crm-db", "app-02", "sso"}},
	{class: "application", name: "intranet", team: apps, attrs: map[string]any{"tier": 3}, on: []string{"app-02", "sso"}},
	{class: "application", name: "mail", team: infra, attrs: map[string]any{"tier": 1, "hosted": "cloud"}, on: []string{"sso"}},
	{class: "business_service", name: "Order Portal", team: apps, on: []string{"order-web"}},
	{class: "business_service", name: "Warehouse Management", team: apps, on: []string{"wms-app", "dal-wifi-ctl", "rno-wifi-ctl"}},
	{class: "business_service", name: "Payroll", team: apps, on: []string{"payroll-app"}},
	{class: "business_service", name: "Email and Calendar", team: infra, on: []string{"mail"}},
	{class: "business_service", name: "Remote Access", team: netT, on: []string{"vpn-gw-01"}},
	{class: "printer", name: "BOS-PRN-3F", team: work, attrs: map[string]any{"location": "Boston HQ, floor 3"}},
	{class: "printer", name: "CHI-PRN-1F", team: work, attrs: map[string]any{"location": "Chicago, floor 1"}},
	{class: "printer", name: "DAL-LABEL-01", team: work, attrs: map[string]any{"location": "Dallas warehouse, bay 1"}},
	{class: "printer", name: "RNO-LABEL-02", team: work, attrs: map[string]any{"location": "Reno warehouse, bay 2"}},
}

type question struct {
	key, label, typ, help string
	options, kinds        []string
	agentOnly             bool
}

var questions = []question{
	{key: "office", label: "Office", typ: "select", options: offices, kinds: []string{"incident", "request"}},
	{key: "department", label: "Department", typ: "select", options: []string{"Finance", "Operations", "Sales", "People", "Customer Support", "IT"}, kinds: []string{"request"}},
	{key: "start_date", label: "Start date", typ: "date", kinds: []string{"request"}},
	{key: "needed_by", label: "Needed by", typ: "date", kinds: []string{"request"}},
	{key: "manager", label: "Line manager", typ: "user", kinds: []string{"request"}},
	{key: "software", label: "System or software", typ: "select", options: []string{"CRM", "Payroll", "Warehouse Management", "Design suite", "Project planner", "Data warehouse"}, kinds: []string{"request"}},
	{key: "access_level", label: "Access level", typ: "select", options: []string{"Read only", "Edit", "Admin"}, kinds: []string{"request"}},
	{key: "equipment", label: "Equipment", typ: "multiselect", options: []string{"Laptop", "Monitor", "Dock", "Headset", "Phone", "Handheld scanner"}, kinds: []string{"request"}},
	{key: "business_reason", label: "Why do you need it?", typ: "long_text", kinds: []string{"request"}},
	{key: "asset_tag", label: "Asset tag", typ: "text", help: "The sticker under your laptop, like HL-04821.", kinds: []string{"incident", "request"}},
	{key: "suspicious_sender", label: "Who sent it?", typ: "email", kinds: []string{"incident"}},
	{key: "clicked_link", label: "Did you open a link or file?", typ: "boolean", kinds: []string{"incident"}},
	{key: "root_cause", label: "Root cause", typ: "long_text", kinds: []string{"problem"}, agentOnly: true},
}

type block = map[string]any

type form struct {
	slug, name, description, kind, team, category, title, success string
	impact, urgency                                               int
	required                                                      []string
	layout                                                        []block
}

func field(key string) block { return block{"type": "field", "key": key} }
func part(t string) block    { return block{"type": t} }

var forms = []form{
	{slug: "new-starter", name: "New starter setup", description: "Accounts and equipment for someone joining your team.", kind: "request", team: desk, category: "Onboarding",
		title: "New starter setup", success: "Thanks. We aim to have everything ready the day before they start.", required: []string{"department", "start_date", "office"},
		layout: []block{{"type": "heading", "text": "About the new starter"}, part("requester"), field("department"), field("manager"),
			{"type": "field", "key": "start_date", "half": true}, {"type": "field", "key": "office", "half": true},
			{"type": "page", "text": "What they need"}, field("equipment"), field("software"), {"type": "details", "label": "Anything else?"}}},
	{slug: "equipment", name: "Request equipment", description: "Laptops, monitors, docks, headsets and scanners.", kind: "request", team: desk, category: "Hardware",
		title: "Equipment request", required: []string{"equipment", "office"},
		layout: []block{part("requester"), field("equipment"), field("needed_by"), field("office"), part("details")}},
	{slug: "access", name: "System access", description: "Ask for access to a business system, or change what you have.", kind: "request", team: apps, category: "Access",
		title: "Access request", required: []string{"software", "access_level", "business_reason"},
		layout: []block{part("requester"), field("software"), {"type": "field", "key": "access_level", "display": "radio"}, field("business_reason")}},
	{slug: "phishing", name: "Report a phishing email", description: "Something looks wrong? Tell the security team.", kind: "incident", team: sec, category: "Security",
		title: "Suspected phishing email", impact: 2, urgency: 1, success: "Thank you for reporting it. Do not reply to the message or open anything in it.",
		required: []string{"clicked_link"},
		layout: []block{{"type": "text", "text": "If you typed your password into a page from this email, change it now, then send this."},
			field("suspicious_sender"), field("clicked_link"), part("files"), part("details")}},
	{slug: "vpn", name: "VPN or remote access problem", description: "Can’t connect from home, or the connection keeps dropping.", kind: "incident", team: netT, category: "Network",
		layout: []block{part("summary"), part("requester"), field("office"), field("asset_tag"), part("details")}},
	{slug: "printer", name: "Printer or label printer", description: "Jams, poor print, or a printer that is offline.", kind: "incident", team: work, category: "Hardware",
		layout: []block{part("summary"), part("requester"), field("office"), part("details")}},
}

// scenario is a kind of thing people ask about, with the way it usually plays out.
type scenario struct {
	weight                   int
	kind, team, category, ci string
	form                     string
	impact, urgency          int
	titles                   []string
	descriptions             []string
	replies, answers, notes  []string
	resolutions              []string
}

var scenarios = []scenario{
	{weight: 10, kind: "incident", team: desk, category: "Accounts", ci: "sso", impact: 3, urgency: 2,
		titles:       []string{"Locked out of my account", "Password reset not arriving", "Can’t sign in this morning", "Account locked after too many tries"},
		descriptions: []string{"I changed my password yesterday and now nothing accepts it.", "The reset email never arrives. I checked spam.", "It says my account is locked and I have a call at ten."},
		replies:      []string{"I’ve unlocked the account. Could you try signing in again and let me know?", "I can see the failed attempts. I’ve sent a temporary password to your phone."},
		answers:      []string{"That worked, thank you.", "Still the same error, I’m afraid."},
		notes:        []string{"Old phone still syncing with the previous password; asked them to remove the account there."},
		resolutions:  []string{"Unlocked the account and reset the password.", "Removed the stale credential on the phone that kept locking the account."}},
	{weight: 9, kind: "incident", team: netT, category: "Network", ci: "vpn-gw-01", form: "vpn", impact: 2, urgency: 2,
		titles:       []string{"VPN drops every few minutes", "VPN won’t connect from home", "Remote access is very slow", "VPN stuck on “connecting”"},
		descriptions: []string{"Started on Monday. My home internet is fine for everything else.", "It connects, then drops after about five minutes.", "I get a certificate warning and then nothing."},
		replies:      []string{"Can you send me the time of the last drop? I’ll check the gateway log.", "Please update the VPN client from the software portal and try again."},
		answers:      []string{"It dropped at 9:42 and again at 9:51.", "Updated, and it has stayed up for an hour."},
		notes:        []string{"Gateway log shows rekey failures for this user. Likely old client version."},
		resolutions:  []string{"Updated the VPN client; connection stable.", "Renewed the user certificate."}},
	{weight: 8, kind: "incident", team: work, category: "Hardware", ci: "BOS-PRN-3F", form: "printer", impact: 3, urgency: 2,
		titles:       []string{"Printer on floor 3 keeps jamming", "Print jobs stuck in the queue", "Printer shows offline", "Prints come out with grey streaks"},
		descriptions: []string{"Third jam today. Several of us are walking to another floor.", "My document has been in the queue for twenty minutes.", "Nobody near me can print."},
		replies:      []string{"I’ll come up and take a look this afternoon.", "I’ve cleared the queue. Can you send it again?"},
		answers:      []string{"Printing now, thanks.", "It jammed again just now."},
		notes:        []string{"Pickup roller worn. Ordered a replacement."},
		resolutions:  []string{"Replaced the pickup roller.", "Cleared the stuck job and restarted the print service."}},
	{weight: 7, kind: "incident", team: work, category: "Warehouse", ci: "DAL-LABEL-01", impact: 2, urgency: 1,
		titles:       []string{"Label printer printing blank labels", "Bay 1 label printer offline", "Shipping labels are cut off"},
		descriptions: []string{"We can’t ship from bay 1 until this is fixed.", "Every third label is blank.", "Barcodes are cut in half and won’t scan."},
		replies:      []string{"Please try the spare ribbon from the cage and tell me what you see.", "I’ve re-sent the label template to the printer."},
		answers:      []string{"New ribbon fixed it.", "Same thing with the new ribbon."},
		notes:        []string{"Print head needs cleaning every shift; add to the opening checklist."},
		resolutions:  []string{"Recalibrated the label printer.", "Replaced the print head."}},
	{weight: 6, kind: "incident", team: netT, category: "Network", ci: "dal-wifi-ctl", impact: 2, urgency: 1,
		titles:       []string{"Scanners lose Wi-Fi in aisle 14", "Wi-Fi dropping in the warehouse", "Handhelds keep reconnecting"},
		descriptions: []string{"Pickers have to walk back to the dock to sync.", "Happens mostly at the far end of the racking.", "Three handhelds today so far."},
		replies:      []string{"We’ll survey that aisle this week.", "I’ve raised the transmit power on the nearest access point."},
		answers:      []string{"Much better since this afternoon.", "Still dropping near the end of the aisle."},
		notes:        []string{"New racking is blocking the access point. Needs a second one."},
		resolutions:  []string{"Added an access point at the end of the aisle.", "Moved the access point above the racking."}},
	{weight: 7, kind: "incident", team: apps, category: "Applications", ci: "wms-app", impact: 2, urgency: 2,
		titles:       []string{"Pick list screen freezes", "Warehouse system is very slow", "Can’t close a shipment", "Stock count shows the wrong number"},
		descriptions: []string{"It freezes for about thirty seconds on each pick.", "Shipment stays in “packing” even after I confirm.", "Count says 12, there are 40 on the shelf."},
		replies:      []string{"Thanks, I can reproduce it. Looking now.", "Can you give me the shipment number?"},
		answers:      []string{"It’s SH-20931.", "Happening for the whole shift now."},
		notes:        []string{"Long-running report query locks the table. Moving the report to off-hours."},
		resolutions:  []string{"Rebuilt the index used by the pick list.", "Released the stuck shipment and fixed the status."}},
	{weight: 7, kind: "incident", team: infra, category: "Email", ci: "mail", impact: 3, urgency: 2,
		titles:       []string{"Not receiving external email", "Calendar invites show the wrong time", "Shared mailbox missing", "Email stuck in outbox"},
		descriptions: []string{"A supplier says they sent it twice.", "Everything is an hour out since the weekend.", "The finance shared mailbox disappeared from my sidebar."},
		replies:      []string{"I found the messages in quarantine and released them.", "Please remove and re-add the account, then check again."},
		answers:      []string{"Got them, thank you.", "Still missing after restarting."},
		resolutions:  []string{"Released from quarantine and allowed the sender domain.", "Re-granted mailbox permission."}},
	{weight: 8, kind: "incident", team: desk, category: "Hardware", impact: 3, urgency: 2,
		titles:       []string{"Laptop won’t turn on", "Screen flickers when docked", "Battery drains in an hour", "Keyboard keys not working", "Laptop very slow since update"},
		descriptions: []string{"No lights at all, even on the charger.", "Only happens on the external monitor.", "It was fine last week."},
		replies:      []string{"Can you bring it to the desk? I’ll have a loaner ready.", "Please try the other dock port and let me know."},
		answers:      []string{"Dropping it off after lunch.", "Same on both ports."},
		notes:        []string{"Loaner issued while this one is with the vendor."},
		resolutions:  []string{"Replaced the dock.", "Swapped the battery under warranty.", "Rolled back the display driver."}},
	{weight: 5, kind: "incident", team: sec, category: "Security", ci: "mail", form: "phishing", impact: 2, urgency: 1,
		titles:       []string{"Suspected phishing email", "Email asking me to buy gift cards", "Fake invoice from a supplier"},
		descriptions: []string{"It looks like it came from our director but the address is odd.", "Asks me to sign in to see a document.", "I haven’t clicked anything."},
		replies:      []string{"Thanks for flagging it. We’ve removed it from all inboxes.", "Did you enter your password on that page?"},
		answers:      []string{"No, I closed it straight away.", "I did, sorry. I’ve changed it now."},
		notes:        []string{"Blocked the sender domain at the mail gateway."},
		resolutions:  []string{"Message purged and sender blocked.", "Password reset and sessions revoked; no further sign-ins seen."}},
	{weight: 3, kind: "incident", team: apps, category: "Applications", ci: "crm", impact: 2, urgency: 2,
		titles:       []string{"CRM shows an error when saving", "Customer records not loading", "CRM export is empty"},
		descriptions: []string{"“Something went wrong” on every save since this morning.", "The list spins forever.", "The file has headers and nothing else."},
		replies:      []string{"I can see the errors in the log. A fix is being tested."},
		answers:      []string{"Thanks for the update."},
		resolutions:  []string{"Rolled out a patch for the save error.", "Corrected the export filter."}},
	{weight: 2, kind: "incident", team: apps, category: "Applications", ci: "payroll-app", impact: 2, urgency: 2,
		titles:       []string{"Payslip not showing", "Payroll run report fails"},
		descriptions: []string{"This month’s payslip is missing.", "The report stops at 60 percent."},
		replies:      []string{"Checking with the payroll team now."},
		answers:      []string{"Appreciated."},
		resolutions:  []string{"Republished the payslip.", "Fixed a record with a missing cost centre."}},
	{weight: 8, kind: "request", team: desk, category: "Hardware", form: "equipment", impact: 3, urgency: 3,
		titles:       []string{"Equipment request"},
		descriptions: []string{"Mine is broken.", "For working from home two days a week.", "We have two new people on the shift.", ""},
		replies:      []string{"Ordered. It should arrive within a week.", "We have one in stock; you can collect it from the desk."},
		answers:      []string{"Great, thank you.", "Could it be delivered to Chicago instead?"},
		resolutions:  []string{"Handed over and recorded against the user.", "Shipped to the office."}},
	{weight: 7, kind: "request", team: apps, category: "Access", form: "access", impact: 3, urgency: 3,
		titles:       []string{"Access request"},
		descriptions: []string{""},
		replies:      []string{"Your manager has confirmed. Setting it up now."},
		answers:      []string{"Thanks!"},
		notes:        []string{"Confirmed with the manager by chat."},
		resolutions:  []string{"Access granted. Sign out and in again to see it."}},
	{weight: 4, kind: "request", team: desk, category: "Onboarding", form: "new-starter", impact: 3, urgency: 2,
		titles:       []string{"New starter setup"},
		descriptions: []string{"They will sit with the early shift.", "Needs the same access as the rest of the team.", ""},
		replies:      []string{"Account created. Laptop is being prepared."},
		answers:      []string{"Perfect, thank you."},
		notes:        []string{"Laptop imaged and in the cupboard."},
		resolutions:  []string{"Account, laptop and access ready for day one."}},
	{weight: 6, kind: "request", team: desk, category: "Software", impact: 3, urgency: 3,
		titles:       []string{"Install the design suite", "Need a PDF editor", "Software licence for project planner", "Install a second browser"},
		descriptions: []string{"For a customer deliverable next week.", "I only need to fill in and sign forms.", ""},
		replies:      []string{"A licence is free; installing remotely this afternoon."},
		answers:      []string{"I’m free after three."},
		resolutions:  []string{"Installed and licensed."}},
	{weight: 3, kind: "request", team: work, category: "Facilities", impact: 3, urgency: 3,
		titles:       []string{"Meeting room screen for a client visit", "Set up a desk for a visitor", "Move my phone to a new desk"},
		descriptions: []string{"Thursday at 2pm in the large room.", ""},
		replies:      []string{"Booked. I’ll test the screen the day before."},
		answers:      []string{"Thank you."},
		resolutions:  []string{"Done and tested."}},
}

type article struct {
	title, category, summary, body, audience string
	tags                                     []string
	draft, featured                          bool
}

var articles = []article{
	{title: "Reset your password", category: "Accounts", featured: true, tags: []string{"password", "sign in", "locked"}, summary: "Reset it yourself in two minutes, from any device.",
		body: "## Before you start\nHave your phone with you for the code.\n\n## Steps\n1. Open the sign-in page and choose **Forgot password**.\n2. Enter your work email.\n3. Type the code sent to your phone.\n4. Choose a passphrase of at least 14 characters.\n\n## Locked out?\nAccounts unlock on their own after 15 minutes. If it keeps happening, an old password is probably still saved on a phone or tablet."},
	{title: "Connect to the VPN from home", category: "Network", featured: true, tags: []string{"vpn", "remote", "home"}, summary: "Set up the VPN client and fix the usual problems.",
		body: "## Connect\n1. Open the VPN client.\n2. Choose **Harborline** and sign in.\n3. Approve the prompt on your phone.\n\n## If it drops\n- Update the client from the software portal.\n- Prefer 5 GHz Wi-Fi or a cable.\n- Note the time it dropped and report it."},
	{title: "Spot a phishing email", category: "Security", featured: true, tags: []string{"phishing", "security", "email"}, summary: "What to look for, and what to do if you clicked.",
		body: "## Warning signs\n- Urgency, or secrecy.\n- A sender address that is close to ours but not ours.\n- Requests for gift cards or bank changes.\n\n## If you clicked\nChange your password, then use **Report a phishing email**. You will not be in trouble for telling us."},
	{title: "Clear a printer jam", category: "Hardware", tags: []string{"printer", "jam"}, summary: "Safe steps before you call us.",
		body: "1. Open the front cover.\n2. Pull paper gently in the direction it travels.\n3. Close the cover and wait for **Ready**.\n\nIf it jams again with fresh paper, report it with the printer’s name."},
	{title: "Change the ribbon on a label printer", category: "Warehouse", tags: []string{"label", "ribbon", "warehouse"}, summary: "For the printers in the shipping bays.",
		body: "1. Switch the printer off.\n2. Lift the cover and release the print head.\n3. Swap the ribbon, shiny side down.\n4. Close, switch on and print a test label."},
	{title: "Add the shared mailbox", category: "Email", tags: []string{"mailbox", "email", "shared"}, summary: "When a team mailbox is missing from your sidebar.",
		body: "Close the mail app and open it again. If it is still missing after ten minutes, ask for access with the **System access** form."},
	{title: "Set up multi-factor sign-in on a new phone", category: "Accounts", featured: true, tags: []string{"mfa", "phone"}, summary: "Move your codes before you wipe the old phone.",
		body: "Keep the old phone until the new one works.\n\n1. Open your account’s security page.\n2. Choose **Add method**.\n3. Scan the code with the new phone.\n4. Remove the old phone."},
	{title: "Order new equipment", category: "Hardware", tags: []string{"laptop", "monitor", "headset"}, summary: "What you can request and how long it takes.",
		body: "Use **Request equipment**. Monitors, docks and headsets are usually in stock. Laptops take about a week."},
	{title: "Warehouse scanners and Wi-Fi", category: "Warehouse", tags: []string{"scanner", "wifi"}, summary: "What to try when a handheld keeps disconnecting.",
		body: "1. Dock the handheld for a minute.\n2. Restart it.\n3. If it drops in one place only, tell us the aisle number."},
	{title: "Join a meeting room screen", category: "Facilities", tags: []string{"meeting", "screen"}, summary: "Share your screen without a cable.",
		body: "Press **Share** in your meeting app and pick the room’s name. The code is shown on the screen."},
	{title: "How leave and payslips work", category: "Payroll", tags: []string{"payslip", "payroll"}, summary: "Where to find payslips and when they appear.",
		body: "Payslips appear in the payroll app on the 25th of each month."},
	{title: "Major incident process", category: "Process", audience: "staff", tags: []string{"p1", "major incident"}, summary: "Who does what in the first thirty minutes of a P1.",
		body: "1. Assign an incident lead.\n2. Open a bridge call.\n3. Post an update every 30 minutes.\n4. Link every related ticket to the parent.\n5. Raise a problem record once service is back."},
	{title: "Unlock a stuck shipment", category: "Applications", audience: "staff", tags: []string{"wms", "shipment"}, summary: "For the applications team when a shipment stays in packing.",
		body: "Check for an open session on the shipment, close it, then re-run the confirm step. Record the shipment number on the ticket."},
	{title: "Issue a loaner laptop", category: "Process", audience: "staff", tags: []string{"loaner", "laptop"}, summary: "Stock, labelling and return.",
		body: "Take the next loaner from the cupboard, note its asset tag on the ticket and set a return date."},
	{title: "Working from a warehouse tablet", category: "Warehouse", draft: true, tags: []string{"tablet"}, summary: "Being written ahead of the tablet rollout.",
		body: "Draft: sign-in, charging and what to do when a tablet is dropped."},
}

var savedReplies = []struct{ name, body, visibility, team string }{
	{"Ask for more detail", "Thanks for getting in touch. Could you tell me when it started, what you were doing, and the exact message you see?", "workspace", ""},
	{"Restart first", "Could you restart the device and try again? That clears most of these. Let me know either way.", "workspace", ""},
	{"We’re on it", "I’ve picked this up and I’m looking into it now. I’ll update you within the hour.", "workspace", ""},
	{"Closing after no reply", "I haven’t heard back, so I’m marking this resolved. Reply here if it’s still happening and it will reopen.", "workspace", ""},
	{"VPN log request", "Please send the time of the last disconnect and the version shown under Help → About.", "team", netT},
	{"Loaner collection", "A loaner is ready at the service desk. Bring your badge.", "team", desk},
}
