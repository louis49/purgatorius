package secrets

// Diagnostic decrit le coffre du systeme pour le journal, apres un echec
// d'ecriture : sous Windows, la version du systeme et le nombre
// d'identifiants deja ranges dans le Gestionnaire d'identification (jamais
// leurs noms ni leur contenu) ; "" ailleurs. Sert a comprendre les refus du
// coffre qu'on ne sait pas reproduire (issue #8 : ERROR_NOT_ENOUGH_MEMORY).
func Diagnostic() string { return diagnostic() }
