package tree

import (
	"reflect"
	"strings"
	"testing"
)

func TestMediaID(t *testing.T) {
	id := hexID('a')
	for value, want := range map[string]string{
		"media/" + id + ".jpg": id,
		id + ".jpg":            id,
		`C:\Users\x\export\media\` + strings.ToUpper(id) + ".JPG": id,
		" media/" + id + ".jpg ":                                  id,
		"media/" + id[:63] + ".jpg":                               "",
		"media/" + id + ".png":                                    "",
		"media/" + id:                                             "",
		"media/" + id[:63] + "g.jpg":                              "",
		"photos/grandma.jpg":                                      "",
		"":                                                        "",
	} {
		if got := mediaID(value); got != want {
			t.Errorf("mediaID(%q) = %q, want %q", value, got, want)
		}
	}
	if ValidMediaID(strings.ToUpper(id)) || ValidMediaID(id[:63]) || ValidMediaID("../"+id[:61]) || !ValidMediaID(id) {
		t.Errorf("ValidMediaID")
	}
}

func TestPhotos(t *testing.T) {
	tr := loadFixture(t, "small")
	a, b, c := homePhoto, hexID('b'), hexID('c')
	if len(tr.MediaIDs()) != 12 || !tr.MediaReferenced(a) || tr.MediaReferenced(b) {
		t.Fatalf("media index: %v", tr.MediaIDs())
	}

	// A second photo goes behind the first and is not the main one.
	run(t, tr, func() (ChangeSet, error) { return tr.AddPhoto("I28", b) }).expect(t, `
		I28
		+ 1 OBJE
		+ 2 FILE media/`+b+`.jpg
		+ 3 FORM jpg`)
	block := func(id string, prim bool) string {
		s := "1 OBJE\n2 FILE media/" + id + ".jpg\n3 FORM jpg\n"
		if prim {
			s += "2 _PRIM Y\n"
		}
		return s
	}
	if got := recordText(t, tr, "I28"); !strings.Contains(got, "2 CONT Két teljes nemzedék van fölötte és alatta.\n"+block(a, true)+block(b, false)+"1 FAMC @F8@\n") {
		t.Errorf("after adding a photo:\n%s", got)
	}
	if got := mustPerson(t, tr, "I28").Photos; !reflect.DeepEqual(got, []Photo{{a, true}, {b, false}}) {
		t.Errorf("photos: %v", got)
	}
	run(t, tr, func() (ChangeSet, error) { return tr.AddPhoto("I28", c) })

	// Main photo: first OBJE and the only one with _PRIM Y.
	r := run(t, tr, func() (ChangeSet, error) { return tr.SetMainPhoto("I28", c) })
	if len(r.diff) != 1 {
		t.Errorf("changed: %v", keys(r.diff))
	}
	if got := recordText(t, tr, "I28"); !strings.Contains(got, "alatta.\n"+block(c, true)+block(a, false)+block(b, false)+"1 FAMC @F8@\n") {
		t.Errorf("after choosing the main photo:\n%s", got)
	}
	if got := mustPerson(t, tr, "I28").Photos; !reflect.DeepEqual(got, []Photo{{c, true}, {a, false}, {b, false}}) {
		t.Errorf("photos: %v", got)
	}
	for _, p := range tr.ViewModel().Persons {
		if p.ID == "I28" && (p.Photo == nil || *p.Photo != c) {
			t.Errorf("view-model photo: %v", p.Photo)
		}
	}
	run(t, tr, func() (ChangeSet, error) { return tr.SetMainPhoto("I28", c) }).expect(t, ``)

	// Removing the main photo promotes the next one.
	r = run(t, tr, func() (ChangeSet, error) { return tr.RemovePhoto("I28", c) })
	r.expect(t, `
		I28
		- 1 OBJE
		- 2 FILE media/`+c+`.jpg
		- 3 FORM jpg`)
	if !reflect.DeepEqual(r.cs.ReleasedMedia, []string{c}) || tr.MediaReferenced(c) {
		t.Errorf("released: %v", r.cs.ReleasedMedia)
	}
	if got := mustPerson(t, tr, "I28").Photos; !reflect.DeepEqual(got, []Photo{{a, true}, {b, false}}) {
		t.Errorf("photos: %v", got)
	}

	// The same photo on two people is released only when the last one lets go.
	run(t, tr, func() (ChangeSet, error) { return tr.AddPhoto("I4", b) }).expect(t, `
		I4
		+ 1 OBJE
		+ 2 FILE media/`+b+`.jpg
		+ 3 FORM jpg
		+ 2 _PRIM Y`)
	r = run(t, tr, func() (ChangeSet, error) { return tr.RemovePhoto("I28", b) })
	if r.cs.ReleasedMedia != nil || !tr.MediaReferenced(b) {
		t.Errorf("released too early: %v", r.cs.ReleasedMedia)
	}
	r = run(t, tr, func() (ChangeSet, error) { return tr.RemovePhoto("I4", b) })
	if !reflect.DeepEqual(r.cs.ReleasedMedia, []string{b}) || tr.MediaReferenced(b) {
		t.Errorf("not released: %v", r.cs.ReleasedMedia)
	}
	r = run(t, tr, func() (ChangeSet, error) { return tr.RemovePhoto("I28", a) })
	if !reflect.DeepEqual(r.cs.ReleasedMedia, []string{a}) || len(mustPerson(t, tr, "I28").Photos) != 0 {
		t.Errorf("last photo: %v", r.cs.ReleasedMedia)
	}
	if len(tr.MediaIDs()) != 11 {
		t.Errorf("media ids: %d", len(tr.MediaIDs()))
	}

	refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.AddPhoto("I99", b) })
	refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.SetMainPhoto("I99", b) })
	refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.RemovePhoto("I99", b) })
	for _, bad := range []string{"", "abc", strings.ToUpper(b), "../../state/accounts.json", b + "\n1 FAMS @F1@", b[:63] + "/"} {
		refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.AddPhoto("I28", bad) })
	}
	refuse(t, tr, ErrAlreadyLinked, func() (ChangeSet, error) {
		return tr.AddPhoto("I1", "984c73453e2f26f3c846aff28d71dac5298e7ab773f4ecf02fc616df55dfb2bd")
	})
	refuse(t, tr, ErrNotLinked, func() (ChangeSet, error) { return tr.SetMainPhoto("I28", b) })
	refuse(t, tr, ErrNotLinked, func() (ChangeSet, error) { return tr.RemovePhoto("I28", b) })
}

// Photos that another program moved into OBJE records are read the same
// way, and removing the last link removes the record.
func TestPhotoRecords(t *testing.T) {
	a, b := hexID('a'), hexID('b')
	tr := parseTree(t, ged(
		"0 @I1@ INDI\n1 NAME Pál /Tóth/\n1 OBJE @M1@\n1 OBJE @M2@\n2 _PRIM Y\n1 OBJE\n2 FILE C:\\photos\\grandpa.jpg\n1 _UID u1\n"+
			"0 @I2@ INDI\n1 NAME Anna /Tóth/\n1 OBJE @M1@\n1 _UID u2\n"+
			"0 @M1@ OBJE\n1 FILE media/"+a+".jpg\n2 FORM jpg\n"+
			"0 @M2@ OBJE\n1 FILE media/"+b+".jpg\n2 FORM jpg\n"))
	if got := mustPerson(t, tr, "I1").Photos; !reflect.DeepEqual(got, []Photo{{a, false}, {b, true}}) {
		t.Fatalf("photos: %v", got)
	}
	if !reflect.DeepEqual(tr.MediaIDs(), []string{a, b}) {
		t.Fatalf("media ids: %v", tr.MediaIDs())
	}
	r := run(t, tr, func() (ChangeSet, error) { return tr.RemovePhoto("I1", b) })
	r.expect(t, `
		I1
		- 1 OBJE @M2@
		M2 deleted`)
	if !reflect.DeepEqual(r.cs.ReleasedMedia, []string{b}) {
		t.Errorf("released: %v", r.cs.ReleasedMedia)
	}
	if got, want := recordText(t, tr, "I1"), "0 @I1@ INDI\n1 NAME Pál /Tóth/\n1 OBJE @M1@\n2 _PRIM Y\n1 OBJE\n2 FILE C:\\photos\\grandpa.jpg\n1 _UID u1\n"; got != want {
		t.Errorf("I1:\n%s", got)
	}
	// M1 is still used by I2.
	r = run(t, tr, func() (ChangeSet, error) { return tr.RemovePhoto("I1", a) })
	r.expect(t, `
		I1
		- 1 OBJE @M1@
		- 2 _PRIM Y`)
	if r.cs.ReleasedMedia != nil || !tr.MediaReferenced(a) {
		t.Errorf("released: %v", r.cs.ReleasedMedia)
	}
}

// Re-ordering moves only the photos' own OBJE lines among their places;
// the first becomes the main photo; a line this application does not read
// as a photo stays where it is.
func TestOrderPhotos(t *testing.T) {
	a, b, c := hexID('a'), hexID('b'), hexID('c')
	obje := func(id string, prim bool) string {
		s := "1 OBJE\n2 FILE media/" + id + ".jpg\n3 FORM jpg\n"
		if prim {
			s += "2 _PRIM Y\n"
		}
		return s
	}
	tr := parseTree(t, ged("0 @I1@ INDI\n1 NAME Ilona /Szabó/\n"+obje(a, true)+"1 OBJE\n2 FILE C:\\képek\\nagyi.jpg\n"+
		obje(b, false)+"1 NOTE Kertész volt.\n"+obje(c, false)+"1 _UID u1\n"))
	r := run(t, tr, func() (ChangeSet, error) { return tr.OrderPhotos("I1", []string{c, a, b}) })
	if len(r.diff) != 1 || r.cs.Op != "order-photos" || r.cs.Person != "I1" {
		t.Errorf("change: %v %q %q", keys(r.diff), r.cs.Op, r.cs.Person)
	}
	want := "0 @I1@ INDI\n1 NAME Ilona /Szabó/\n" + obje(c, true) + "1 OBJE\n2 FILE C:\\képek\\nagyi.jpg\n" +
		obje(a, false) + "1 NOTE Kertész volt.\n" + obje(b, false) + "1 _UID u1\n"
	if got := recordText(t, tr, "I1"); got != want {
		t.Errorf("after re-ordering:\n%s\nwant\n%s", got, want)
	}
	if got := mustPerson(t, tr, "I1").Photos; !reflect.DeepEqual(got, []Photo{{c, true}, {a, false}, {b, false}}) {
		t.Errorf("photos: %v", got)
	}
	if r.cs.ReleasedMedia != nil {
		t.Errorf("released: %v", r.cs.ReleasedMedia)
	}
	// The same order again changes nothing.
	run(t, tr, func() (ChangeSet, error) { return tr.OrderPhotos("I1", []string{c, a, b}) }).expect(t, ``)
	// Undo puts the old order back.
	before := recordText(t, tr, "I1")
	r = run(t, tr, func() (ChangeSet, error) { return tr.OrderPhotos("I1", []string{b, c, a}) })
	run(t, tr, func() (ChangeSet, error) { return tr.Revert(r.cs) })
	if got := recordText(t, tr, "I1"); got != before {
		t.Errorf("after revert:\n%s\nwant\n%s", got, before)
	}

	for _, bad := range [][]string{nil, {a, b}, {a, b, c, c}, {a, a, b}, {a, b, hexID('d')}, {a, b, strings.ToUpper(c)}} {
		refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.OrderPhotos("I1", bad) })
	}
	refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.OrderPhotos("I9", []string{a}) })
}
