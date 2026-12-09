package synchro

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/louis49/purgatorius/internal/cache"
	"github.com/louis49/purgatorius/internal/imap"
	"github.com/louis49/purgatorius/internal/imap/imaptest"
)

// corbeille : met le Purgatoire a la corbeille contre la fausse boite.
func corbeille(t *testing.T, c *cache.Cache, b *imaptest.Boite, attendu int) (BilanCorbeille, error) {
	t.Helper()
	opt := Options{Adresse: "moi@example.invalid", MotDePasse: "x",
		Connecter: func(context.Context) (*imap.Client, error) { return b.Connecter(t), nil }}
	return MettreALaCorbeille(context.Background(), c, opt, attendu, nil)
}

// synchronise : boite de test synchronisee, messages uids envoyes au Purgatoire.
func synchronise(t *testing.T, uids ...uint32) (*imaptest.Boite, *cache.Cache) {
	t.Helper()
	b, c := boiteTest(), cacheTest(t)
	if _, err := lancer(t, c, b, Options{}); err != nil {
		t.Fatal(err)
	}
	if lot, err := c.EnvoyerPurgatoire(uids); err != nil || lot.Nombre != len(uids) {
		t.Fatalf("envoi : %+v %v", lot, err)
	}
	return b, c
}

func uidsDe(ms []imaptest.Message) []uint32 {
	var out []uint32
	for _, m := range ms {
		out = append(out, m.UID)
	}
	slices.Sort(out)
	return out
}

func deplacements(b *imaptest.Boite) []string {
	var out []string
	for _, cmd := range b.Commandes() {
		if strings.HasPrefix(cmd, "UID MOVE") {
			out = append(out, cmd)
		}
	}
	return out
}

func etatPurgatoire(t *testing.T, c *cache.Cache) cache.EtatPurgatoire {
	t.Helper()
	e, err := c.EtatDuPurgatoire()
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// Le Purgatoire, et lui seul, part a la corbeille ; il sort du cache et du
// Purgatoire ; une synchro suivante ne le fait pas revenir.
func TestCorbeilleDeplaceLePurgatoire(t *testing.T) {
	b, c := synchronise(t, 2, 5)
	bilan, err := corbeille(t, c, b, 2)
	if err != nil || bilan.Deplaces != 2 || bilan.Taille != 7000 || bilan.Absents != 0 {
		t.Fatalf("bilan : %+v %v", bilan, err)
	}
	if got := uidsDe(b.Corbeille); !slices.Equal(got, []uint32{2, 5}) {
		t.Fatalf("dans la corbeille : %v", got)
	}
	if d := deplacements(b); len(d) != 1 || d[0] != `UID MOVE 2,5 "`+imaptest.NomCorbeille+`"` {
		t.Fatalf("deplacements : %q", d)
	}
	if e := etatPurgatoire(t, c); e.Nombre != 0 || e.TotalNombre != 3 {
		t.Fatalf("apres : %+v", e)
	}
	b.OublierCommandes() // la synchro, elle, doit rester en lecture seule
	if bilan, err := lancer(t, c, b, Options{}); err != nil || bilan.Total != 3 {
		t.Fatalf("synchro suivante : %+v %v", bilan, err)
	}
	if n := nombre(t, c); n != 3 {
		t.Fatalf("messages en cache : %d", n)
	}
}

// L'UID du cache n'est qu'un candidat : s'il designe un autre message (ici
// renumerote sans changement d'UIDVALIDITY), ce message n'est pas touche, et
// le bon est retrouve par son X-GM-MSGID.
func TestCorbeilleVerifieChaqueUID(t *testing.T) {
	b, c := synchronise(t, 2)
	b.Messages[1].UID = 20 // le message 0x102
	b.Messages = append(b.Messages, imaptest.Message{UID: 2, GmMsgID: 0x999, Taille: 1, De: "autre@x.example", ModSeq: 20})
	bilan, err := corbeille(t, c, b, 1)
	if err != nil || bilan.Deplaces != 1 {
		t.Fatalf("bilan : %+v %v", bilan, err)
	}
	if len(b.Corbeille) != 1 || b.Corbeille[0].GmMsgID != 0x102 || b.Corbeille[0].UID != 20 {
		t.Fatalf("dans la corbeille : %+v", b.Corbeille)
	}
}

// Un message deja parti de « Tous les messages » sort du Purgatoire sans
// commande ; les autres partent.
func TestCorbeilleMessageDejaParti(t *testing.T) {
	b, c := synchronise(t, 2, 5)
	b.Messages = slices.DeleteFunc(b.Messages, func(m imaptest.Message) bool { return m.UID == 5 })
	bilan, err := corbeille(t, c, b, 2)
	if err != nil || bilan.Deplaces != 1 || bilan.Absents != 1 {
		t.Fatalf("bilan : %+v %v", bilan, err)
	}
	if e := etatPurgatoire(t, c); e.Nombre != 0 {
		t.Fatalf("Purgatoire : %+v", e)
	}
}

// Numerotation changee depuis la synchro : refus, rien n'est deplace.
func TestCorbeilleRefuseUneAutreNumerotation(t *testing.T) {
	b, c := synchronise(t, 2)
	b.UIDValidity = 99
	if _, err := corbeille(t, c, b, 1); !errors.Is(err, ErrNumerotation) {
		t.Fatalf("erreur : %v", err)
	}
	if len(deplacements(b)) != 0 || len(b.Corbeille) != 0 {
		t.Fatal("messages deplaces malgre la numerotation changee")
	}
	if e := etatPurgatoire(t, c); e.Nombre != 1 {
		t.Fatalf("Purgatoire touche : %+v", e)
	}
}

// Le Purgatoire ne correspond plus a l'affichage : refus, sans connexion.
func TestCorbeilleRefuseUnEcart(t *testing.T) {
	b, c := synchronise(t, 2, 5)
	avant := len(b.Commandes())
	if _, err := corbeille(t, c, b, 3); !errors.Is(err, ErrEcartCorbeille) {
		t.Fatalf("erreur : %v", err)
	}
	if len(b.Commandes()) != avant {
		t.Fatal("connexion ouverte malgre l'ecart")
	}
}

// Coupure au deuxieme lot : le premier est sorti du cache et du Purgatoire,
// le second y reste ; une relance le termine.
func TestCorbeilleInterrompueReprend(t *testing.T) {
	avant := lotCorbeille
	lotCorbeille = 1
	defer func() { lotCorbeille = avant }()
	b, c := synchronise(t, 2, 5)
	b.CoupureMoveApres = 2
	if _, err := corbeille(t, c, b, 2); err == nil {
		t.Fatal("coupure non signalee")
	}
	if got := uidsDe(b.Corbeille); !slices.Equal(got, []uint32{2}) {
		t.Fatalf("dans la corbeille : %v", got)
	}
	if e := etatPurgatoire(t, c); e.Nombre != 1 || e.TotalNombre != 4 {
		t.Fatalf("apres coupure : %+v", e)
	}
	b.CoupureMoveApres = 0
	if bilan, err := corbeille(t, c, b, 1); err != nil || bilan.Deplaces != 1 {
		t.Fatalf("relance : %+v %v", bilan, err)
	}
	if got := uidsDe(b.Corbeille); !slices.Equal(got, []uint32{2, 5}) {
		t.Fatalf("dans la corbeille : %v", got)
	}
}

// sansPause : les lots refuses sont rejoues sans attendre.
func sansPause(t *testing.T) {
	t.Helper()
	avant := pauseRefus
	pauseRefus = 0
	t.Cleanup(func() { pauseRefus = avant })
}

// Un refus passager du serveur : le lot est rejoue une fois, tel quel, et
// passe ; rien n'est refuse.
func TestCorbeilleRejoueUnRefusPassager(t *testing.T) {
	sansPause(t)
	b, c := synchronise(t, 2, 5)
	b.RefusMovePassagers = 1
	bilan, err := corbeille(t, c, b, 2)
	if err != nil || bilan.Deplaces != 2 || bilan.Refuses != 0 {
		t.Fatalf("bilan : %+v %v", bilan, err)
	}
	if d := deplacements(b); len(d) != 2 || d[0] != d[1] {
		t.Fatalf("deplacements : %q", d)
	}
	if e := etatPurgatoire(t, c); e.Nombre != 0 {
		t.Fatalf("Purgatoire : %+v", e)
	}
}

// Un message refuse par le serveur fait refuser son lot : le lot est coupe
// en deux jusqu'au message seul. Le message refuse reste au Purgatoire et en
// cache, les autres partent, sans erreur.
func TestCorbeilleLaisseLesRefusesAuPurgatoire(t *testing.T) {
	sansPause(t)
	b, c := synchronise(t, 2, 3, 5)
	b.RefusMove = map[uint32]bool{5: true}
	bilan, err := corbeille(t, c, b, 3)
	if err != nil || bilan.Deplaces != 2 || bilan.Taille != 5000 || bilan.Refuses != 1 {
		t.Fatalf("bilan : %+v %v", bilan, err)
	}
	if got := uidsDe(b.Corbeille); !slices.Equal(got, []uint32{2, 3}) {
		t.Fatalf("dans la corbeille : %v", got)
	}
	// 2:3,5 refuse deux fois, puis 2 ; 3,5 refuse ; 3 ; 5 refuse.
	if d := deplacements(b); len(d) != 6 {
		t.Fatalf("deplacements : %q", d)
	}
	if e := etatPurgatoire(t, c); e.Nombre != 1 || e.TotalNombre != 3 {
		t.Fatalf("Purgatoire : %+v", e)
	}
	// Relance : seul le refuse est tente, il l'est encore.
	bilan, err = corbeille(t, c, b, 1)
	if err != nil || bilan.Deplaces != 0 || bilan.Refuses != 1 {
		t.Fatalf("relance : %+v %v", bilan, err)
	}
}

// Aucun message d'un lot ne passe, meme seul : le refus ne tient pas a un
// message. Tout s'arrete sur le texte du serveur, rien n'est compte refuse,
// le Purgatoire reste entier.
func TestCorbeilleArreteSiRienNePasse(t *testing.T) {
	sansPause(t)
	b, c := synchronise(t, 2, 5)
	b.RefusMove = map[uint32]bool{2: true, 5: true}
	bilan, err := corbeille(t, c, b, 2)
	if err == nil || !strings.Contains(err.Error(), "System Error") {
		t.Fatalf("erreur : %v", err)
	}
	if bilan.Deplaces != 0 || bilan.Refuses != 0 || len(b.Corbeille) != 0 {
		t.Fatalf("bilan : %+v, corbeille %v", bilan, b.Corbeille)
	}
	if e := etatPurgatoire(t, c); e.Nombre != 2 {
		t.Fatalf("Purgatoire : %+v", e)
	}
}

// Les lots suivants partent apres un lot en partie refuse ; un lot d'un seul
// message refuse est compte refuse, sans arret.
func TestCorbeilleContinueApresUnRefus(t *testing.T) {
	sansPause(t)
	avant := lotCorbeille
	lotCorbeille = 1
	defer func() { lotCorbeille = avant }()
	b, c := synchronise(t, 2, 5, 8)
	b.RefusMove = map[uint32]bool{2: true}
	var etapes []string
	opt := Options{Adresse: "moi@example.invalid", MotDePasse: "x",
		Connecter: func(context.Context) (*imap.Client, error) { return b.Connecter(t), nil }}
	bilan, err := MettreALaCorbeille(context.Background(), c, opt, 3, func(e string, f, n int) { etapes = append(etapes, fmt.Sprintf("%s %d/%d", e, f, n)) })
	if err != nil || bilan.Deplaces != 2 || bilan.Refuses != 1 {
		t.Fatalf("bilan : %+v %v", bilan, err)
	}
	if got := uidsDe(b.Corbeille); !slices.Equal(got, []uint32{5, 8}) {
		t.Fatalf("dans la corbeille : %v", got)
	}
	// Verification d'abord (lots de 1), puis deplacement jusqu'au total.
	attendues := []string{"verification 0/3", "verification 1/3", "verification 2/3", "verification 3/3",
		"deplacement 0/3", "deplacement 1/3", "deplacement 2/3", "deplacement 3/3"}
	if !slices.Equal(etapes, attendues) {
		t.Fatalf("avancement : %q", etapes)
	}
}

// Une coupure reseau pendant la decoupe d'un lot refuse arrete tout : ce qui
// est parti est sorti du cache, le reste est au Purgatoire.
func TestCorbeilleCoupureDansLaDecoupe(t *testing.T) {
	sansPause(t)
	b, c := synchronise(t, 2, 3, 5)
	b.RefusMove = map[uint32]bool{5: true}
	b.CoupureMoveApres = 4 // 2:3,5 deux fois, 2, puis coupure sur 3,5
	bilan, err := corbeille(t, c, b, 3)
	if err == nil || bilan.Deplaces != 1 {
		t.Fatalf("bilan : %+v %v", bilan, err)
	}
	if e := etatPurgatoire(t, c); e.Nombre != 2 {
		t.Fatalf("Purgatoire : %+v", e)
	}
}
