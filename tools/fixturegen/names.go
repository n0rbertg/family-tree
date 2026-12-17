package main

// Invented Hungarian-style names. Surnames and given names are common ones
// combined at random; a short list of well-known real people is refused (see
// famous) so that no card in a demo reads like a celebrity.

// surnames: the first block is drawn three times as often as the last.
var surnames = []string{
	// very common
	"Kovács", "Szabó", "Tóth", "Nagy", "Horváth", "Varga", "Kiss", "Molnár", "Németh", "Farkas",
	"Balogh", "Papp", "Takács", "Juhász", "Mészáros",
	// common
	"Lakatos", "Oláh", "Simon", "Rácz", "Fekete", "Szilágyi", "Török", "Fehér", "Balázs", "Gál",
	"Szűcs", "Kocsis", "Pintér", "Fodor", "Szalai", "Sipos", "Magyar", "Lukács", "Gulyás", "Bíró",
	"Király", "Katona", "Jakab", "Bogdán", "Boros", "Fazekas", "Kelemen", "Antal", "Somogyi", "Hegedűs",
	// less common, with the letters and digraphs the layout has to cope with
	"Váradi", "Fülöp", "Orosz", "Vincze", "Veres", "Budai", "Csonka", "Csizmadia", "Gyurkó", "Gyenes",
	"Zsigmond", "Zsoldos", "Szőke", "Győri", "Csányi", "Erdős", "Kőszegi", "Szőllősi", "Csikós", "Gyöngyösi",
	"Zsiros", "Bozsó", "Dudás", "Halász", "Illés", "Major", "Vörös", "Bakos", "Hajdú", "Bárány",
	"Dobos", "Kardos", "Sárközi", "Vadász", "Szekeres", "Csordás", "Gyimesi", "Zsolnai", "Füzesi", "Őri",
	"Ürmös", "Ács", "Ördög", "Ötvös", "Újvári", "Árvai", "Égető", "Szűrös", "Zsámboki", "Lőrincz",
}

func surnameWeights() []int {
	w := make([]int, len(surnames))
	for i := range w {
		switch {
		case i < 15:
			w[i] = 6
		case i < 45:
			w[i] = 3
		default:
			w[i] = 2
		}
	}
	return w
}

// Given names by sex and period: before 1900, 1900 to 1959, from 1960.
var givenNames = map[byte][3][]string{
	'M': {
		{"János", "István", "József", "Ferenc", "Mihály", "András", "György", "Pál", "Imre", "Sándor",
			"Lajos", "Károly", "Antal", "Gábor", "Márton", "Péter", "Mátyás", "Lőrinc", "Vendel", "Ignác",
			"Dániel", "Gergely", "Bálint", "Zsigmond", "Ádám", "Benedek", "Tamás", "Dezső", "Kálmán", "Béla",
			"Gyula", "Géza", "Árpád", "Ernő", "Jenő", "Vilmos", "Rezső", "Ödön", "Elek", "Illés"},
		{"László", "István", "József", "János", "Ferenc", "Sándor", "Lajos", "Gyula", "Béla", "Zoltán",
			"Imre", "Tibor", "Károly", "Géza", "Miklós", "Ernő", "Jenő", "Dezső", "Árpád", "Kálmán",
			"Endre", "Ottó", "György", "Pál", "Antal", "Mihály", "András", "Csaba", "Attila", "Zsolt",
			"Gábor", "Tamás", "Péter", "Győző", "Szilárd", "Ákos"},
		{"Zoltán", "László", "Gábor", "Attila", "Péter", "Tamás", "Zsolt", "Csaba", "András", "Balázs",
			"Gergő", "Dávid", "Ádám", "Bence", "Máté", "Levente", "Dániel", "Márk", "Kristóf", "Nimród",
			"Szabolcs", "Krisztián", "Roland", "Richárd", "Bálint", "Dominik", "Áron", "Zalán", "Botond", "Milán",
			"Olivér", "Marcell", "Zsombor", "Csongor", "Győző", "Gyula", "Szilárd", "Ábel", "Örs", "Előd"},
	},
	'F': {
		{"Mária", "Erzsébet", "Anna", "Katalin", "Julianna", "Zsuzsanna", "Rozália", "Terézia", "Borbála", "Ilona",
			"Éva", "Ágnes", "Judit", "Veronika", "Franciska", "Eszter", "Zsófia", "Sára", "Klára", "Magdolna",
			"Margit", "Etelka", "Piroska", "Gizella", "Irma", "Vilma", "Emília", "Hermina", "Lídia", "Karolina",
			"Johanna", "Apollónia", "Orsolya", "Csilla"},
		{"Mária", "Erzsébet", "Ilona", "Margit", "Irén", "Julianna", "Katalin", "Éva", "Anna", "Rozália",
			"Gizella", "Piroska", "Jolán", "Etelka", "Aranka", "Zsuzsanna", "Edit", "Ibolya", "Klára", "Ágnes",
			"Magdolna", "Márta", "Györgyi", "Csilla", "Judit", "Teréz", "Valéria", "Olga", "Sarolta", "Szeréna"},
		{"Katalin", "Éva", "Zsuzsanna", "Ildikó", "Erika", "Andrea", "Judit", "Ágnes", "Krisztina", "Mónika",
			"Tímea", "Szilvia", "Anita", "Gabriella", "Anikó", "Edit", "Csilla", "Györgyi", "Zsófia", "Anna",
			"Hanna", "Réka", "Dóra", "Eszter", "Viktória", "Petra", "Fanni", "Lilla", "Boglárka", "Emese",
			"Enikő", "Kinga", "Orsolya", "Nóra", "Luca", "Jázmin", "Zselyke", "Csenge", "Gréta", "Szonja",
			"Dorottya", "Gyöngyi", "Tünde", "Emőke"},
	},
}

// famous holds full names (Hungarian order) that belong to well-known real
// people. The generator draws again instead of using one.
var famous = map[string]bool{
	"Nagy Imre": true, "Nagy László": true, "Szabó Magda": true, "Szabó Lőrinc": true, "Szabó István": true,
	"Tóth Árpád": true, "Papp László": true, "Kovács László": true, "Németh László": true,
	"Juhász Gyula": true, "Juhász Ferenc": true, "Kocsis Zoltán": true, "Kocsis Sándor": true,
	"Fekete István": true, "Molnár Ferenc": true, "Bíró László": true, "Lukács György": true,
	"Kiss József": true, "Varga Zoltán": true, "Horváth Ádám": true, "Balázs Béla": true,
	"Simon István": true, "Török Sándor": true, "Farkas Bertalan": true, "Király Béla": true,
	"Gál Sándor": true, "Sipos Péter": true, "Erdős Pál": true, "Jakab Elek": true,
	"Fodor József": true, "Pintér Béla": true, "Hajdú Péter": true, "Illés Béla": true,
	"Lakatos Géza": true, "Antal József": true, "Török Ferenc": true,
}

var places = []string{
	"Kecskemét", "Nagykőrös", "Cegléd", "Kiskunfélegyháza", "Szentes", "Csongrád", "Hódmezővásárhely",
	"Makó", "Gyula", "Békéscsaba", "Mezőtúr", "Törökszentmiklós", "Jászberény", "Kiskőrös", "Kalocsa",
	"Baja", "Szolnok", "Szeged",
}

var cities = []string{"Budapest", "Szeged", "Debrecen", "Győr", "Pécs", "Miskolc", "Székesfehérvár", "Kecskemét"}

var occupations = map[byte][3][]string{
	'M': {
		{"földműves", "juhász", "kovács", "molnár", "takács", "csizmadia", "ács", "bognár", "kádár", "szűcs",
			"kocsis", "halász", "tanító", "kántor", "kereskedő", "napszámos", "gulyás", "kőműves"},
		{"földműves", "kőműves", "asztalos", "lakatos", "vasutas", "tanító", "cipész", "szabó", "kereskedő",
			"gépész", "bányász", "hentes", "pék", "postás", "könyvelő", "mérnök"},
		{"mérnök", "tanár", "sofőr", "villanyszerelő", "programozó", "orvos", "könyvelő", "eladó", "gépész",
			"jogász", "szakács", "rendőr", "agrármérnök", "asztalos", "közgazdász", "informatikus"},
	},
	'F': {
		{"szolgáló", "varrónő", "bába", "háztartásbeli", "napszámos", "szövőnő"},
		{"varrónő", "tanítónő", "háztartásbeli", "ápolónő", "eladó", "gyári munkás", "postai tisztviselő",
			"szövőnő", "óvónő"},
		{"tanár", "ápoló", "könyvelő", "orvos", "óvónő", "eladó", "jogász", "mérnök", "fodrász", "közgazdász",
			"gyógyszerész", "pszichológus", "újságíró", "informatikus"},
	},
}

func period(year int) int {
	switch {
	case year < 1900:
		return 0
	case year < 1960:
		return 1
	}
	return 2
}

// namePeriod blurs the borders between the periods so names change gradually.
func namePeriod(r *rng, year int) int {
	return period(year + r.between(-12, 12))
}

func pickGiven(r *rng, sex byte, year int) string {
	return r.pick(givenNames[sex][namePeriod(r, year)])
}

func pickSurname(r *rng, not string) string {
	w := surnameWeights()
	for {
		s := surnames[r.weighted(w)]
		if s != not {
			return s
		}
	}
}
