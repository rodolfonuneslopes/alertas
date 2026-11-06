package ipma

// Area is one IPMA warning area (idAreaAviso). The app covers mainland
// Portugal only, where each area is a district. IPMA's feed also has areas
// for Madeira and the Azores; they are not listed here, and their warnings
// are dropped when the feed is read.
type Area struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// TimeZone is where times are shown to people and alert days are counted:
// mainland Portugal.
const TimeZone = "Europe/Lisbon"

// Areas is the list of the 18 mainland warning areas, in display order.
// Names match api.ipma.pt/open-data/distrits-islands.json.
var Areas = []Area{
	{"AVR", "Aveiro"},
	{"BJA", "Beja"},
	{"BRG", "Braga"},
	{"BGC", "Bragança"},
	{"CBO", "Castelo Branco"},
	{"CBR", "Coimbra"},
	{"EVR", "Évora"},
	{"FAR", "Faro"},
	{"GDA", "Guarda"},
	{"LRA", "Leiria"},
	{"LSB", "Lisboa"},
	{"PTG", "Portalegre"},
	{"PTO", "Porto"},
	{"STM", "Santarém"},
	{"STB", "Setúbal"},
	{"VCT", "Viana do Castelo"},
	{"VRL", "Vila Real"},
	{"VIS", "Viseu"},
}

var areaByID = func() map[string]Area {
	m := make(map[string]Area, len(Areas))
	for _, a := range Areas {
		m[a.ID] = a
	}
	return m
}()

// AreaByID looks up a warning area by its IPMA code (e.g. "LSB").
func AreaByID(id string) (Area, bool) {
	a, ok := areaByID[id]
	return a, ok
}
