// Touche de commande des raccourcis : Cmd sur Mac (Ctrl+clic y vaut un clic
// droit), Ctrl ailleurs (sous Windows et Linux, metaKey est la touche Windows
// ou Super, gardee par le systeme).
export const surMac = /Mac/.test(navigator.platform || navigator.userAgent || '');

// commande : la touche de commande est enfoncee pendant l'evenement.
export const commande = (ev) => (surMac ? ev.metaKey : ev.ctrlKey);

// ajout : Maj ou la touche de commande, qui ajoutent un bloc a la selection.
export const ajout = (ev) => ev.shiftKey || commande(ev);

// nomCommande : libelle de la touche dans les textes d'aide.
export const nomCommande = surMac ? 'Cmd' : 'Ctrl';
