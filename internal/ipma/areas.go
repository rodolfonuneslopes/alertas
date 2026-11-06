package ipma

// Region groups warning areas the way the UI and the bot present them.
type Region string

const (
	Continente Region = "continente"
	Madeira    Region = "madeira"
	Acores     Region = "acores"
)

// Area is one IPMA warning area (idAreaAviso). On the mainland each area is a
// district; Madeira and the Azores are split into IPMA-specific zones.
type Area struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Region   Region `json:"region"`
	TimeZone string `json:"timeZone"` // IANA zone used to display times to people in this area
}

// Areas is the full list of the 25 warning areas, in display order. Names
// match api.ipma.pt/open-data/distrits-islands.json where that file has the
// area; MCN and MRM are not listed there and are named after IPMA's site.
var Areas = []Area{
	{"AVR", "Aveiro", Continente, lisbon},
	{"BJA", "Beja", Continente, lisbon},
	{"BRG", "Braga", Continente, lisbon},
	{"BGC", "Bragança", Continente, lisbon},
	{"CBO", "Castelo Branco", Continente, lisbon},
	{"CBR", "Coimbra", Continente, lisbon},
	{"EVR", "Évora", Continente, lisbon},
	{"FAR", "Faro", Continente, lisbon},
	{"GDA", "Guarda", Continente, lisbon},
	{"LRA", "Leiria", Continente, lisbon},
	{"LSB", "Lisboa", Continente, lisbon},
	{"PTG", "Portalegre", Continente, lisbon},
	{"PTO", "Porto", Continente, lisbon},
	{"STM", "Santarém", Continente, lisbon},
	{"STB", "Setúbal", Continente, lisbon},
	{"VCT", "Viana do Castelo", Continente, lisbon},
	{"VRL", "Vila Real", Continente, lisbon},
	{"VIS", "Viseu", Continente, lisbon},
	{"MCN", "Madeira – Costa Norte", Madeira, madeiraTZ},
	{"MCS", "Madeira – Costa Sul", Madeira, madeiraTZ},
	{"MRM", "Madeira – Regiões Montanhosas", Madeira, madeiraTZ},
	{"MPS", "Porto Santo", Madeira, madeiraTZ},
	{"AOC", "Açores – Grupo Ocidental", Acores, azores},
	{"ACE", "Açores – Grupo Central", Acores, azores},
	{"AOR", "Açores – Grupo Oriental", Acores, azores},
}

const (
	lisbon    = "Europe/Lisbon"
	madeiraTZ = "Atlantic/Madeira"
	azores    = "Atlantic/Azores"
)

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
