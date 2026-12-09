package app

import (
	"errors"
	"log"
	"time"

	"github.com/louis49/purgatorius/internal/comptes"
	"github.com/louis49/purgatorius/internal/secrets"
	"github.com/louis49/purgatorius/internal/synchro"
)

// EvCorbeille : avancement d'une mise a la corbeille.
const EvCorbeille = "corbeille:progression"

// EvCorbeilleFin : fin d'une mise a la corbeille (donnees : FinCorbeille).
// Un ecran recree pendant l'operation n'a pas lance l'appel : c'est par cet
// evenement qu'il en recoit l'issue.
const EvCorbeilleFin = "corbeille:fin"

// errCorbeilleEnCours : une mise a la corbeille du compte est en cours.
var errCorbeilleEnCours = errors.New("mise a la corbeille en cours")

// ProgressionCorbeille : donnees de EvCorbeille.
type ProgressionCorbeille struct {
	Compte string `json:"compte"`
	Etape  string `json:"etape"` // synchro.CorbeilleVerification puis synchro.CorbeilleDeplacement
	Faits  int    `json:"faits"`
	Total  int    `json:"total"`
}

// FinCorbeille : donnees de EvCorbeilleFin.
type FinCorbeille struct {
	Compte   string            `json:"compte"`
	Resultat ResultatCorbeille `json:"resultat"`
}

// CorbeilleEnCours renvoie le dernier avancement de la mise a la corbeille
// en cours du compte, ou une progression vide (Etape "") s'il n'y en a pas.
// Un ecran recree pendant l'operation (l'utilisateur est alle ailleurs puis
// revenu) s'en sert pour la reafficher au lieu du bouton.
func (a *App) CorbeilleEnCours(id string) ProgressionCorbeille {
	a.mu.Lock()
	defer a.mu.Unlock()
	if p := a.corbeilles[id]; p != nil {
		return *p
	}
	return ProgressionCorbeille{}
}

// ResultatCorbeille : issue d'une mise a la corbeille. Apres une erreur, les
// compteurs disent ce qui est deja parti (le reste est encore au Purgatoire).
type ResultatCorbeille struct {
	Deplaces int    `json:"deplaces"`
	Taille   int64  `json:"taille"`
	Absents  int    `json:"absents"`
	Ambigus  int    `json:"ambigus"`
	Refuses  int    `json:"refuses"` // refuses par le serveur meme seuls : laisses au Purgatoire
	Code     string `json:"code"`    // "" si reussi ; ecart, numerotation, corbeille_absente, en_cours ou un code de synchro
	Detail   string `json:"detail"`  // texte de l'erreur, jamais le mot de passe
}

// MettreALaCorbeille met a la corbeille de Gmail tout le Purgatoire du
// compte : les messages que la revue affiche, au nombre de attendu (sinon
// rien ne part, code « ecart »). La synchro du compte est arretee avant et
// refusee pendant. Les messages restent 30 jours dans la corbeille de Gmail.
// Sauf refus immediat (en_cours, compte inconnu), l'issue est aussi emise
// (EvCorbeilleFin), apres la fin de l'operation.
func (a *App) MettreALaCorbeille(id string, attendu int) ResultatCorbeille {
	a.mu.Lock()
	if err := a.verifierCompte(id); err != nil {
		a.mu.Unlock()
		return ResultatCorbeille{Code: synchro.ErreurAutre, Detail: err.Error()}
	}
	if a.corbeilles[id] != nil {
		a.mu.Unlock()
		return ResultatCorbeille{Code: "en_cours"}
	}
	a.corbeilles[id] = &ProgressionCorbeille{Compte: id, Etape: synchro.CorbeilleVerification, Total: attendu}
	a.mu.Unlock()
	res := a.mettreALaCorbeille(id, attendu)
	a.mu.Lock()
	delete(a.corbeilles, id)
	a.mu.Unlock()
	a.emettre(EvCorbeilleFin, FinCorbeille{Compte: id, Resultat: res})
	return res
}

// mettreALaCorbeille : MettreALaCorbeille, une fois l'operation enregistree
// dans a.corbeilles (dont chaque avancement met a jour l'entree).
func (a *App) mettreALaCorbeille(id string, attendu int) ResultatCorbeille {

	if err := a.arreterSynchro(id, 10*time.Second); err != nil {
		return ResultatCorbeille{Code: synchro.ErreurAutre, Detail: err.Error()}
	}
	r, err := comptes.Lire()
	if err != nil {
		return ResultatCorbeille{Code: synchro.ErreurAutre, Detail: err.Error()}
	}
	c, ok := r.Compte(id)
	if !ok {
		return ResultatCorbeille{Code: synchro.ErreurAutre, Detail: "compte inconnu"}
	}
	mdp, err := secrets.Lire(secrets.Cle{ID: id, Adresse: c.Adresse})
	if err != nil {
		return ResultatCorbeille{Code: synchro.ErreurAutre, Detail: err.Error()}
	}
	cc, err := a.ouvrirCache(id)
	if err != nil {
		return ResultatCorbeille{Code: synchro.ErreurAutre, Detail: err.Error()}
	}
	defer cc.Fermer()

	debut := time.Now()
	opt := synchro.Options{Adresse: c.Adresse, MotDePasse: mdp, Connecter: a.connecterIMAP}
	b, err := synchro.MettreALaCorbeille(a.contexte(), cc, opt, attendu, func(etape string, faits, total int) {
		p := ProgressionCorbeille{Compte: id, Etape: etape, Faits: faits, Total: total}
		a.mu.Lock()
		a.corbeilles[id] = &p
		a.mu.Unlock()
		a.emettre(EvCorbeille, p)
	})
	res := ResultatCorbeille{Deplaces: b.Deplaces, Taille: b.Taille, Absents: b.Absents, Ambigus: b.Ambigus, Refuses: b.Refuses}
	log.Printf("corbeille %s : %d deplaces, %d deja partis, %d ambigus, %d refuses, en %v", id, b.Deplaces, b.Absents, b.Ambigus, b.Refuses, time.Since(debut).Round(time.Millisecond))
	if err != nil {
		res.Detail = err.Error()
		switch {
		case errors.Is(err, synchro.ErrEcartCorbeille):
			res.Code = "ecart"
		case errors.Is(err, synchro.ErrNumerotation):
			res.Code = "numerotation"
		case errors.Is(err, synchro.ErrCorbeilleAbsente):
			res.Code = "corbeille_absente"
		default:
			res.Code = synchro.CodeErreur(err)
		}
		log.Printf("corbeille %s interrompue : %s (%s)", id, res.Code, res.Detail)
	}
	return res
}
