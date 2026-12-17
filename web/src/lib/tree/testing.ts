// A small invented family for the unit tests of the tree code.
//
//   G1 = G2          G3 = G4            (grandparents)
//      |                |
//   F  =  M          (F: father, M: mother)        X = Y   (parents of S)
//      |                                              |
//   A (no partner)   P = S                         (S is P's first partner)
//                    P = T                         (second family)
//                    P = ?                         (third family, partner unknown)
//      children of P and S: C1, C2; of P and T: C3; of P alone: C4
//
//   L: nobody's child, no partner.         O: child of a family without parents.
//   Q: child of a single mother (N).
//   Cousins K1 (child of U1) and K2 (child of U2) marry; U1 and U2 are both
//   children of R1 = R2, so their child Z has R1 and R2 twice among the
//   great-grandparents.
import { indexViewModel, type Family, type Person, type Sex, type TreeIndex } from './model';

function person(
  id: string,
  sex: Sex,
  given: string,
  surname: string,
  famc: string[],
  fams: string[],
): Person {
  return {
    id,
    uid: `uid-${id}`,
    names: [{ type: 'birth', given, surname }],
    sex,
    birthYear: 1900,
    deathYear: null,
    deceased: false,
    photo: null,
    famc,
    fams,
  };
}

function family(id: string, partners: [string | null, string | null], children: string[]): Family {
  return { id, partners, children, marrYear: null };
}

export function sampleTree(): TreeIndex {
  return indexViewModel({
    rev: 1,
    persons: [
      person('G1', 'M', 'Gergely', 'Vadas', [], ['FG1']),
      person('G2', 'F', 'Borbála', 'Csorba', [], ['FG1']),
      person('G3', 'M', 'Vince', 'Halmos', [], ['FG2']),
      person('G4', 'F', 'Etelka', 'Rigó', [], ['FG2']),
      person('F', 'M', 'Ambrus', 'Vadas', ['FG1'], ['FP']),
      person('M', 'F', 'Piroska', 'Halmos', ['FG2'], ['FP']),
      person('A', 'F', 'Emese', 'Vadas', ['FP'], []),
      person('P', 'M', 'Botond', 'Vadas', ['FP'], ['F1', 'F2', 'F3']),
      person('X', 'M', 'Kornél', 'Sipos', [], ['FX']),
      person('Y', 'F', 'Hajnalka', 'Bodor', [], ['FX']),
      person('S', 'F', 'Villő', 'Sipos', ['FX'], ['F1']),
      person('T', 'F', 'Zsófia', 'Major', [], ['F2']),
      person('C1', 'F', 'Kincső', 'Vadas', ['F1'], []),
      person('C2', 'M', 'Zalán', 'Vadas', ['F1'], []),
      person('C3', 'M', 'Soma', 'Vadas', ['F2'], []),
      person('C4', 'F', 'Lenke', 'Vadas', ['F3'], []),
      person('L', 'U', 'Árvácska', 'Magányos', [], []),
      person('O', 'F', 'Ilka', 'Lelenc', ['FO'], []),
      person('O2', 'M', 'Jenő', 'Lelenc', ['FO'], []),
      person('N', 'F', 'Rozina', 'Egyed', [], ['FN']),
      person('Q', 'M', 'Menyhért', 'Egyed', ['FN'], []),
      person('R1', 'M', 'Lőrinc', 'Ősi', [], ['FR']),
      person('R2', 'F', 'Orsolya', 'Régi', [], ['FR']),
      person('U1', 'M', 'Tódor', 'Ősi', ['FR'], ['FU1']),
      person('U2', 'F', 'Tekla', 'Ősi', ['FR'], ['FU2']),
      person('W1', 'F', 'Flóra', 'Idegen', [], ['FU1']),
      person('W2', 'M', 'Kelemen', 'Másik', [], ['FU2']),
      person('K1', 'M', 'Bulcsú', 'Ősi', ['FU1'], ['FK']),
      person('K2', 'F', 'Csilla', 'Másik', ['FU2'], ['FK']),
      person('Z', 'F', 'Zille', 'Ősi', ['FK'], []),
    ],
    families: [
      family('FG1', ['G1', 'G2'], ['F']),
      family('FG2', ['G3', 'G4'], ['M']),
      family('FP', ['F', 'M'], ['A', 'P']),
      family('FX', ['X', 'Y'], ['S']),
      family('F1', ['P', 'S'], ['C1', 'C2']),
      family('F2', ['P', 'T'], ['C3']),
      family('F3', ['P', null], ['C4']),
      family('FO', [null, null], ['O', 'O2']),
      family('FN', [null, 'N'], ['Q']),
      family('FR', ['R1', 'R2'], ['U1', 'U2']),
      family('FU1', ['U1', 'W1'], ['K1']),
      family('FU2', ['W2', 'U2'], ['K2']),
      family('FK', ['K1', 'K2'], ['Z']),
    ],
  });
}
