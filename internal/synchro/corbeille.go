package synchro

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"time"

	"github.com/louis49/purgatorius/internal/cache"
	"github.com/louis49/purgatorius/internal/imap"
)

// Mise a la corbeille du Purgatoire : la seule action qui modifie la boite.
//
// Ce qui part est exactement ce que la revue affiche (cache.CiblesCorbeille).
// Les UID du cache ne sont que des candidats : dans la session, apres controle
// d'UIDVALIDITY, chacun est verifie par son X-GM-MSGID ; un message qui ne
// correspond pas est cherche par son X-GM-MSGID (UID SEARCH). Les messages
// sont deplaces (UID MOVE) de « Tous les messages » vers la corbeille, par
// lots ; chaque lot deplace sort aussitot du cache et du Purgatoire, si bien
// qu'une interruption laisse un etat coherent et qu'une relance reprend ce qui
// reste. Dans Gmail, la corbeille garde les messages 30 jours.
//
// Un lot refuse par le serveur (NO, par exemple « System Error (Failure) »
// chez Gmail) est rejoue une fois apres une pause, puis coupe en deux jusqu'au
// message seul (voir deplacer) : les messages refuses un par un restent au
// Purgatoire (BilanCorbeille.Refuses), les autres partent. Un lot dont aucun
// message ne passe arrete tout : le refus n'est alors pas lie a un message.

var (
	// ErrCorbeilleAbsente : pas de dossier special-use \Trash en IMAP.
	ErrCorbeilleAbsente = errors.New(`dossier "Corbeille" introuvable en IMAP`)
	// ErrEcartCorbeille : le Purgatoire ne correspond plus a ce qui etait
	// affiche ; rien n'est envoye.
	ErrEcartCorbeille = errors.New("le Purgatoire a change depuis son affichage")
	// ErrNumerotation : UIDVALIDITY de la boite differente de celle du cache
	// (ou cache jamais synchronise) : une synchro doit d'abord le remettre a jour.
	ErrNumerotation = errors.New("numerotation de la boite changee depuis la derniere synchro")
)

// lotCorbeille : messages par commande (FETCH de verification, MOVE).
// Variable pour les tests.
var lotCorbeille = 100

// pauseRefus : attente avant de rejouer un lot refuse par le serveur.
// Variable pour les tests.
var pauseRefus = 2 * time.Second

// BilanCorbeille : issue d'une mise a la corbeille.
type BilanCorbeille struct {
	Deplaces int   // messages mis a la corbeille
	Taille   int64 // leur taille
	Absents  int   // deja hors de « Tous les messages » : retires du Purgatoire
	Ambigus  int   // X-GM-MSGID porte par plusieurs UID : laisses au Purgatoire
	Refuses  int   // refuses par le serveur, meme seuls : laisses au Purgatoire
}

// sur : un message du Purgatoire et son UID verifie dans la session.
type sur struct {
	uid   uint32
	cible cache.Cible
}

// refusServeur : err est un refus du serveur (NO), apres lequel la session
// reste utilisable. Une erreur reseau ou un BAD (commande mal formee) n'en est
// pas un.
func refusServeur(err error) (*imap.ErreurServeur, bool) {
	var es *imap.ErreurServeur
	if errors.As(err, &es) && es.Statut == "NO" {
		return es, true
	}
	return nil, false
}

// deplacement : la mise a la corbeille des lots d'une session. fait recoit
// chaque morceau deplace (a sortir du cache aussitot) ; refuses accumule les
// messages refuses seuls, dernier le dernier refus du serveur.
type deplacement struct {
	ctx     context.Context
	cli     *imap.Client
	vers    string
	fait    func([]sur) error
	refuses []sur
	dernier *imap.ErreurServeur
}

// lot met part a la corbeille par UID MOVE. Sur un refus du serveur : si
// rejouer, le meme lot est rejoue apres pauseRefus ; s'il est encore refuse,
// il est coupe en deux, chaque moitie traitee sans pause, jusqu'au message
// seul, ajoute alors a refuses. Toute autre erreur arrete tout.
//
// Gmail ignore les UID deja partis : rejouer un lot en partie deplace avant
// le refus est sans danger. Un message ainsi parti, puis refuse seul, reste
// au Purgatoire jusqu'a la synchro suivante, qui l'en retire.
func (d *deplacement) lot(part []sur, rejouer bool) error {
	uids := make([]uint32, len(part))
	for k, x := range part {
		uids[k] = x.uid
	}
	essayer := func() (bool, error) {
		err := d.cli.Deplacer(imap.Ensemble(uids), d.vers)
		if err == nil {
			return true, d.fait(part)
		}
		es, ok := refusServeur(err)
		if !ok {
			return false, err
		}
		d.dernier = es
		return false, nil
	}
	if ok, err := essayer(); ok || err != nil {
		return err
	}
	if rejouer {
		log.Printf("corbeille : lot de %d refuse par le serveur (%s), nouvel essai", len(part), d.dernier.Texte)
		select {
		case <-d.ctx.Done():
			return d.ctx.Err()
		case <-time.After(pauseRefus):
		}
		if ok, err := essayer(); ok || err != nil {
			return err
		}
		log.Printf("corbeille : lot de %d refuse de nouveau (%s), decoupe", len(part), d.dernier.Texte)
	}
	if len(part) == 1 {
		d.refuses = append(d.refuses, part[0])
		return nil
	}
	if err := d.ctx.Err(); err != nil {
		return err
	}
	m := len(part) / 2
	if err := d.lot(part[:m], false); err != nil {
		return err
	}
	return d.lot(part[m:], false)
}

// MettreALaCorbeille met a la corbeille de Gmail les messages du Purgatoire.
// attendu : nombre affiche par la revue (0 : pas de controle). rappel (peut
// etre nil) recoit l'avancement (deplaces, total).
func MettreALaCorbeille(ctx context.Context, c *cache.Cache, opt Options, attendu int, rappel func(faits, total int)) (BilanCorbeille, error) {
	var b BilanCorbeille
	echec := func(err error) (BilanCorbeille, error) {
		if ctx.Err() != nil {
			return b, ctx.Err()
		}
		return b, err
	}
	cibles, err := c.CiblesCorbeille()
	if err != nil {
		return b, err
	}
	if attendu > 0 && len(cibles) != attendu {
		return b, ErrEcartCorbeille
	}
	if len(cibles) == 0 {
		return b, nil
	}
	validiteCache, err := c.Meta("uidvalidity")
	if err != nil {
		return b, err
	}

	if opt.Hote == "" {
		opt.Hote = imap.HoteGmail
	}
	if opt.Connecter == nil {
		opt.Connecter = func(ctx context.Context) (*imap.Client, error) { return imap.Connecter(ctx, opt.Hote) }
	}
	cli, err := opt.Connecter(ctx)
	if err != nil {
		return echec(err)
	}
	defer cli.Fermer()
	if err := cli.Authentifier(opt.Adresse, opt.MotDePasse); err != nil {
		return echec(err)
	}
	if !cli.Capacite("MOVE") || !cli.Capacite("X-GM-EXT-1") {
		return b, errors.New("le serveur n'annonce pas MOVE et X-GM-EXT-1")
	}
	dossiers, err := cli.Dossiers()
	if err != nil {
		return echec(err)
	}
	tous, corbeille := "", ""
	for _, d := range dossiers {
		switch {
		case d.Special(`\All`):
			tous = d.Nom
		case d.Special(`\Trash`):
			corbeille = d.Nom
		}
	}
	if tous == "" {
		return b, ErrTousLesMessagesAbsent
	}
	if corbeille == "" {
		return b, ErrCorbeilleAbsente
	}
	etat, err := cli.Selectionner(tous)
	if err != nil {
		return echec(err)
	}
	if validiteCache == "" || validiteCache != strconv.FormatUint(uint64(etat.UIDValidity), 10) {
		return b, ErrNumerotation
	}

	// Verification des candidats dans la session.
	var surs []sur
	var aChercher []cache.Cible
	for i := 0; i < len(cibles); i += lotCorbeille {
		part := cibles[i:min(i+lotCorbeille, len(cibles))]
		uids := make([]uint32, len(part))
		for k, x := range part {
			uids[k] = x.UID
		}
		lus, err := cli.GmMsgIDs(imap.Ensemble(uids))
		if err != nil {
			return echec(err)
		}
		for _, x := range part {
			if lus[x.UID] == x.GmMsgID {
				surs = append(surs, sur{x.UID, x})
			} else {
				aChercher = append(aChercher, x)
			}
		}
	}
	var absents []uint64
	for _, x := range aChercher {
		uids, err := cli.ChercherGmMsgID(x.GmMsgID)
		if err != nil {
			return echec(err)
		}
		switch len(uids) {
		case 0:
			absents = append(absents, x.GmMsgID)
		case 1:
			surs = append(surs, sur{uids[0], x})
		default:
			b.Ambigus++
		}
	}
	if len(absents) > 0 {
		if err := c.SortirDeLaBoite(absents); err != nil {
			return b, err
		}
		b.Absents = len(absents)
	}

	// Deplacement, lot par lot ; chaque morceau deplace sort du cache.
	slices.SortFunc(surs, func(x, y sur) int { return int(int64(x.uid) - int64(y.uid)) })
	total := len(surs)
	if rappel != nil {
		rappel(0, total)
	}
	faits := 0 // deplaces ou refuses : l'avancement
	fait := func(morceau []sur) error {
		gms := make([]uint64, len(morceau))
		var taille int64
		for k, x := range morceau {
			gms[k] = x.cible.GmMsgID
			taille += x.cible.Taille
		}
		if err := c.SortirDeLaBoite(gms); err != nil {
			// Deplaces chez Gmail mais encore en cache : la prochaine synchro
			// les retirera (ils ne sont plus dans « Tous les messages »).
			return err
		}
		b.Deplaces += len(morceau)
		b.Taille += taille
		faits += len(morceau)
		if rappel != nil {
			rappel(faits, total)
		}
		return nil
	}
	d := &deplacement{ctx: ctx, cli: cli, vers: corbeille, fait: fait}
	for i := 0; i < total; i += lotCorbeille {
		if err := ctx.Err(); err != nil {
			return b, err
		}
		part := surs[i:min(i+lotCorbeille, total)]
		refusesAvant := len(d.refuses)
		err := d.lot(part, true)
		nouveaux := len(d.refuses) - refusesAvant
		if err != nil {
			b.Refuses = len(d.refuses)
			return echec(fmt.Errorf("mise a la corbeille : %w", err))
		}
		if len(part) > 1 && nouveaux == len(part) {
			// Rien n'est passe, meme message par message : le refus tient au
			// serveur ou au compte, pas a un message. Ce lot et les suivants
			// restent au Purgatoire ; le dernier refus est rendu tel quel.
			d.refuses = d.refuses[:refusesAvant]
			b.Refuses = len(d.refuses)
			return b, fmt.Errorf("mise a la corbeille : %w", d.dernier)
		}
		b.Refuses = len(d.refuses)
		if nouveaux > 0 {
			faits += nouveaux
			if rappel != nil {
				rappel(faits, total)
			}
		}
	}
	if b.Ambigus > 0 {
		log.Printf("corbeille : %d messages ambigus laisses au Purgatoire", b.Ambigus)
	}
	if b.Refuses > 0 {
		log.Printf("corbeille : %d messages refuses par le serveur laisses au Purgatoire", b.Refuses)
	}
	_ = cli.Deconnecter()
	return b, nil
}
