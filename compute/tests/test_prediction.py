"""课本经典例子的预测结果（验收标准：结构与课本一致）。"""

from collections import Counter

import pytest

from app.constants.codes import (
    CAVEAT_CONFIRMED_BY_EXPERIMENT,
    CAVEAT_METAL_STRUCTURE_EXPERIMENTAL,
    CAVEAT_NEAR_BOUNDARY,
    CAVEAT_POLYMORPH,
    CAVEAT_RADIUS_RATIO_EMPIRICAL,
    CAVEAT_STOICHIOMETRY_EMPIRICAL,
    CAVEAT_STOICHIOMETRY_OUTSIDE_BAND,
    ERROR_COMPOSITION_NOT_SUPPORTED,
    ERROR_FORMULA_CHARGE_UNBALANCED,
    ERROR_SINGLE_ELEMENT_COUNT,
    ERROR_VALENCE_NOT_SUPPORTED,
    RULE_RADIUS_RATIO,
    RULE_RUTILE_EXPERIMENTAL,
    RULE_WURTZITE_EXPERIMENTAL,
)
from app.constants.elements import UNSUPPORTED_VALENCE_FORMULAS
from app.domain.notice import DomainError
from app.domain.prediction import (
    FAMILY_COVALENT,
    FAMILY_IONIC,
    FAMILY_METALLIC,
    Candidate,
    predict_structure,
)
from app.constants.structures import (
    KNOWN_IONIC_STRUCTURES,
    PROTOTYPE_ANTIFLUORITE,
    PROTOTYPE_BODY_CENTERED_CUBIC,
    PROTOTYPE_CESIUM_CHLORIDE,
    PROTOTYPE_DIAMOND,
    PROTOTYPE_FACE_CENTERED_CUBIC,
    PROTOTYPE_FLUORITE,
    PROTOTYPE_HEXAGONAL_CLOSE_PACKED,
    PROTOTYPE_ROCK_SALT,
    PROTOTYPE_RUTILE,
    PROTOTYPE_WURTZITE,
    PROTOTYPE_ZINC_BLENDE,
)

# 与课本晶胞边长比较时允许的误差（Å）：硬球模型本身就有几个百分点的偏差。
CELL_EDGE_TOLERANCE_ANGSTROM = 0.01


def only_candidate(formula: str) -> Candidate:
    """取唯一的候选结构；出现多个说明规则需要复核。"""
    result = predict_structure(formula)
    assert len(result.candidates) == 1, f"{formula} 不该给出多个候选结构"
    return result.candidates[0]


def atoms_per_symbol(candidate: Candidate) -> Counter[str]:
    return Counter(atom.element.symbol for atom in candidate.cell.atoms)


def caveat_codes(candidate: Candidate) -> set[str]:
    return {caveat.code for caveat in candidate.caveats}


def test_sodium_chloride_is_rock_salt():
    result = predict_structure("NaCl")
    candidate = result.candidates[0]

    assert result.family == FAMILY_IONIC
    assert candidate.prototype == PROTOTYPE_ROCK_SALT
    assert candidate.coordination_number == 6
    assert candidate.cell.edge_a_angstrom == pytest.approx(
        5.66, abs=CELL_EDGE_TOLERANCE_ANGSTROM
    )
    assert atoms_per_symbol(candidate) == {"Na": 4, "Cl": 4}
    assert candidate.rule.code == RULE_RADIUS_RATIO
    assert CAVEAT_CONFIRMED_BY_EXPERIMENT in caveat_codes(candidate)


def test_cesium_chloride_cell_edge():
    candidate = only_candidate("CsCl")

    assert candidate.prototype == PROTOTYPE_CESIUM_CHLORIDE
    assert candidate.coordination_number == 8
    assert candidate.cell.edge_a_angstrom == pytest.approx(
        4.02, abs=CELL_EDGE_TOLERANCE_ANGSTROM
    )
    assert atoms_per_symbol(candidate) == {"Cs": 1, "Cl": 1}


def test_calcium_fluoride_is_fluorite():
    candidate = only_candidate("CaF2")

    assert candidate.prototype == PROTOTYPE_FLUORITE
    assert candidate.coordination_number == 8
    assert candidate.cell.edge_a_angstrom == pytest.approx(
        5.38, abs=CELL_EDGE_TOLERANCE_ANGSTROM
    )
    assert atoms_per_symbol(candidate) == {"Ca": 4, "F": 8}


def test_sodium_oxide_is_antifluorite():
    """2:1 的离子晶体按个数比取反萤石型：阴离子做面心立方，阳离子填满四面体空隙。"""
    candidate = only_candidate("Na2O")

    assert candidate.prototype == PROTOTYPE_ANTIFLUORITE
    # 配位数按阳离子计：Na+ 填四面体空隙，是 4 配位；O2- 才是 8 配位。
    assert candidate.coordination_number == 4
    assert candidate.cell.edge_a_angstrom == pytest.approx(
        5.59, abs=CELL_EDGE_TOLERANCE_ANGSTROM
    )
    assert atoms_per_symbol(candidate) == {"Na": 8, "O": 4}
    # Na2O 是课本经典反萤石型，已收录实验结构，不再附加“推断/偏离”警告。
    assert CAVEAT_CONFIRMED_BY_EXPERIMENT in caveat_codes(candidate)
    assert CAVEAT_STOICHIOMETRY_OUTSIDE_BAND not in caveat_codes(candidate)
    assert CAVEAT_STOICHIOMETRY_EMPIRICAL not in caveat_codes(candidate)


def test_uncurated_one_to_two_composition_gets_empirical_caveat():
    """BaCl2 半径比在理想区间，但不是萤石型；必须提示结果按个数比推断。"""
    candidate = only_candidate("BaCl2")

    assert candidate.prototype == PROTOTYPE_FLUORITE
    assert CAVEAT_STOICHIOMETRY_EMPIRICAL in caveat_codes(candidate)
    assert CAVEAT_STOICHIOMETRY_OUTSIDE_BAND not in caveat_codes(candidate)


def test_outside_band_one_to_two_composition_keeps_outside_caveat():
    candidate = only_candidate("CaCl2")

    assert candidate.prototype == PROTOTYPE_FLUORITE
    assert CAVEAT_STOICHIOMETRY_EMPIRICAL in caveat_codes(candidate)
    assert CAVEAT_STOICHIOMETRY_OUTSIDE_BAND in caveat_codes(candidate)


def test_magnesium_fluoride_is_rutile():
    """MgF2 按离子个数比是 1:2，但实测不是萤石型，而是四方金红石型。"""
    candidate = only_candidate("MgF2")

    assert candidate.prototype == PROTOTYPE_RUTILE
    assert candidate.coordination_number == 6
    assert candidate.cell.edge_a_angstrom == pytest.approx(
        4.62, abs=CELL_EDGE_TOLERANCE_ANGSTROM
    )
    assert candidate.cell.edge_c_angstrom == pytest.approx(
        3.05, abs=CELL_EDGE_TOLERANCE_ANGSTROM
    )
    assert candidate.cell.angle_gamma_degree == pytest.approx(90.0)
    assert atoms_per_symbol(candidate) == {"Mg": 2, "F": 4}
    assert candidate.rule.code == RULE_RUTILE_EXPERIMENTAL


def test_titanium_dioxide_is_rutile():
    result = predict_structure("TiO2")
    candidate = result.candidates[0]

    assert result.family == FAMILY_IONIC
    assert candidate.prototype == PROTOTYPE_RUTILE
    assert candidate.coordination_number == 6
    assert candidate.cell.edge_a_angstrom == pytest.approx(
        4.59, abs=CELL_EDGE_TOLERANCE_ANGSTROM
    )
    assert candidate.cell.edge_c_angstrom == pytest.approx(
        2.96, abs=CELL_EDGE_TOLERANCE_ANGSTROM
    )
    assert atoms_per_symbol(candidate) == {"Ti": 2, "O": 4}
    assert candidate.rule.code == RULE_RUTILE_EXPERIMENTAL


def test_zinc_sulfide_is_wurtzite_with_polymorph_caveat():
    candidate = only_candidate("ZnS")

    assert candidate.prototype == PROTOTYPE_WURTZITE
    assert candidate.coordination_number == 4
    assert candidate.cell.edge_a_angstrom == pytest.approx(
        3.82, abs=CELL_EDGE_TOLERANCE_ANGSTROM
    )
    assert candidate.cell.edge_c_angstrom == pytest.approx(
        6.26, abs=CELL_EDGE_TOLERANCE_ANGSTROM
    )
    assert candidate.cell.angle_gamma_degree == pytest.approx(120.0)
    assert atoms_per_symbol(candidate) == {"Zn": 2, "S": 2}
    assert candidate.rule.code == RULE_WURTZITE_EXPERIMENTAL
    assert CAVEAT_POLYMORPH in caveat_codes(candidate)
    assert CAVEAT_NEAR_BOUNDARY in caveat_codes(candidate)


def test_zinc_oxide_is_wurtzite():
    candidate = only_candidate("ZnO")

    assert candidate.prototype == PROTOTYPE_WURTZITE
    assert candidate.coordination_number == 4
    assert candidate.cell.edge_a_angstrom == pytest.approx(
        3.25, abs=CELL_EDGE_TOLERANCE_ANGSTROM
    )
    assert candidate.cell.edge_c_angstrom == pytest.approx(
        5.21, abs=CELL_EDGE_TOLERANCE_ANGSTROM
    )
    assert candidate.cell.angle_gamma_degree == pytest.approx(120.0)
    assert atoms_per_symbol(candidate) == {"Zn": 2, "O": 2}
    assert candidate.rule.code == RULE_WURTZITE_EXPERIMENTAL


def test_diamond_cell_edge():
    result = predict_structure("C")
    candidate = result.candidates[0]

    assert result.family == FAMILY_COVALENT
    assert candidate.prototype == PROTOTYPE_DIAMOND
    assert candidate.cell.edge_a_angstrom == pytest.approx(
        3.56, abs=CELL_EDGE_TOLERANCE_ANGSTROM
    )
    assert len(candidate.cell.atoms) == 8


def test_silicon_carbide_is_zinc_blende():
    candidate = only_candidate("SiC")

    assert candidate.prototype == PROTOTYPE_ZINC_BLENDE
    assert candidate.cell.edge_a_angstrom == pytest.approx(
        4.34, abs=CELL_EDGE_TOLERANCE_ANGSTROM
    )
    assert atoms_per_symbol(candidate) == {"Si": 4, "C": 4}


def test_copper_is_face_centered_cubic():
    result = predict_structure("Cu")
    candidate = result.candidates[0]

    assert result.family == FAMILY_METALLIC
    assert candidate.prototype == PROTOTYPE_FACE_CENTERED_CUBIC
    assert candidate.coordination_number == 12
    assert candidate.cell.edge_a_angstrom == pytest.approx(
        3.62, abs=CELL_EDGE_TOLERANCE_ANGSTROM
    )
    assert len(candidate.cell.atoms) == 4
    assert CAVEAT_METAL_STRUCTURE_EXPERIMENTAL in caveat_codes(candidate)


def test_iron_is_body_centered_cubic():
    candidate = only_candidate("Fe")

    assert candidate.prototype == PROTOTYPE_BODY_CENTERED_CUBIC
    assert candidate.coordination_number == 8
    assert candidate.cell.edge_a_angstrom == pytest.approx(
        2.91, abs=CELL_EDGE_TOLERANCE_ANGSTROM
    )


def test_magnesium_is_hexagonal_close_packed():
    candidate = only_candidate("Mg")

    assert candidate.prototype == PROTOTYPE_HEXAGONAL_CLOSE_PACKED
    assert candidate.cell.edge_a_angstrom == pytest.approx(
        3.21, abs=CELL_EDGE_TOLERANCE_ANGSTROM
    )
    assert candidate.cell.edge_c_angstrom == pytest.approx(
        5.21, abs=CELL_EDGE_TOLERANCE_ANGSTROM
    )
    assert candidate.cell.angle_gamma_degree == pytest.approx(120.0)


def test_zinc_uses_the_measured_hexagonal_cell():
    """Zn 的实测 c/a 约为 1.856，不应被画成理想 HCP 的 1.633。"""
    candidate = only_candidate("Zn")

    assert candidate.prototype == PROTOTYPE_HEXAGONAL_CLOSE_PACKED
    assert candidate.cell.edge_a_angstrom == pytest.approx(
        2.665, abs=CELL_EDGE_TOLERANCE_ANGSTROM
    )
    assert candidate.cell.edge_c_angstrom == pytest.approx(
        4.947, abs=CELL_EDGE_TOLERANCE_ANGSTROM
    )


def test_fractional_coordinates_stay_inside_cell():
    """分数坐标必须落在 [0, 1)，否则前端会把原子画到晶胞外面。"""
    for formula in ("NaCl", "CaF2", "ZnO", "ZnS", "MgF2", "TiO2", "C", "Cu", "Mg"):
        candidate = only_candidate(formula)
        for atom in candidate.cell.atoms:
            for value in atom.fractional_coordinates:
                assert 0.0 <= value < 1.0


@pytest.mark.parametrize(
    ("formula", "expected_prototype"), sorted(KNOWN_IONIC_STRUCTURES.items())
)
def test_known_ionic_compounds_match_experiment(formula: str, expected_prototype: str):
    """课本经典化合物必须给出实验测定的结构型（半径比规则只做对照）。"""
    candidate = only_candidate(formula)

    assert candidate.prototype == expected_prototype


def test_unlisted_ionic_pair_falls_back_to_radius_ratio(monkeypatch):
    """把经典表里的 NaCl 临时移除，验证 1:1 组合仍按半径比规则给结果。

    规则结果是“最可能”的配位数，不代表实验值；实际结构以实验测定为准。
    """
    monkeypatch.delitem(KNOWN_IONIC_STRUCTURES, "NaCl")
    candidate = only_candidate("NaCl")

    assert candidate.prototype == PROTOTYPE_ROCK_SALT
    assert candidate.rule.code == RULE_RADIUS_RATIO
    assert CAVEAT_RADIUS_RATIO_EMPIRICAL in caveat_codes(candidate)


@pytest.mark.parametrize(
    ("formula", "expected_code"),
    [
        ("H2O", ERROR_COMPOSITION_NOT_SUPPORTED),
        ("O", ERROR_COMPOSITION_NOT_SUPPORTED),
        ("Al2O3", ERROR_COMPOSITION_NOT_SUPPORTED),
        ("NaCl2", ERROR_FORMULA_CHARGE_UNBALANCED),
        # NaO / MgS2 更像下标笔误，不能提示“价态未收录”。
        ("NaO", ERROR_FORMULA_CHARGE_UNBALANCED),
        ("MgS2", ERROR_FORMULA_CHARGE_UNBALANCED),
        ("Fe2O3", ERROR_VALENCE_NOT_SUPPORTED),
        ("Ti2O3", ERROR_VALENCE_NOT_SUPPORTED),
        ("Na2O2", ERROR_VALENCE_NOT_SUPPORTED),
        ("FeS2", ERROR_VALENCE_NOT_SUPPORTED),
    ],
)
def test_uncovered_composition_reports_translatable_code(formula: str, expected_code: str):
    with pytest.raises(DomainError) as error_info:
        predict_structure(formula)

    assert error_info.value.notice.code == expected_code


@pytest.mark.parametrize("formula", sorted(UNSUPPORTED_VALENCE_FORMULAS))
def test_unsupported_valence_formulas_are_recognized(formula: str):
    """数据表里的每个变价式子都应给出“价态未收录”，而不是下标错误。"""
    with pytest.raises(DomainError) as error_info:
        predict_structure(formula)

    assert error_info.value.notice.code == ERROR_VALENCE_NOT_SUPPORTED


@pytest.mark.parametrize("formula", ["Na2", "Cu2", "C2", "C60"])
def test_single_element_with_a_subscript_is_rejected(formula: str):
    """单质只接受一个原子；不要静默忽略下标。"""
    with pytest.raises(DomainError) as error_info:
        predict_structure(formula)

    assert error_info.value.notice.code == ERROR_SINGLE_ELEMENT_COUNT
    assert error_info.value.notice.params["formula"] == formula
