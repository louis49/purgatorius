// Traductions FR / EN. t('cle', { n: 3 }) remplace {n} dans le texte ;
// {coffre}, sauf s'il est donne, devient le nom du coffre des mots de passe
// du systeme (Trousseau, Gestionnaire d'identification, Secret Service).
import { ref } from 'vue';
import { textes } from './locales.js';

export const langue = ref('fr');

export function choisirLangue(l) {
  langue.value = l === 'en' ? 'en' : 'fr';
  document.documentElement.lang = langue.value;
}

export function langueSysteme() {
  return (navigator.language || 'fr').toLowerCase().startsWith('fr') ? 'fr' : 'en';
}

// Systeme d'exploitation (runtime.GOOS, donne par Etat au lancement).
export const systeme = ref('');

export function choisirSysteme(s) {
  systeme.value = s || '';
}

// cleCoffre : texte du nom du coffre ; Secret Service hors macOS et Windows
// (Linux, BSD).
function cleCoffre() {
  return 'coffre.' + (systeme.value === 'darwin' || systeme.value === 'windows' ? systeme.value : 'linux');
}

function texte(cle) {
  return (textes[langue.value] && textes[langue.value][cle]) ?? textes.fr[cle] ?? cle;
}

export function t(cle, params = {}) {
  return texte(cle).replace(/\{(\w+)\}/g, (_, k) => (params[k] ?? (k === 'coffre' ? texte(cleCoffre()) : '')));
}
