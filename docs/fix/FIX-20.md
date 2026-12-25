# FIX-20: the readings page says "settled on paper" for a room moved out in the app

Status: Fixed 2026-12-25, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: move a room out in the app; open the readings of an earlier month.
- Actual: "Đã trả phòng và tính theo sổ." Expected: "Đã trả phòng." — agreed where: SPEC-10 FR-12.

## 2. Failing test — before touching the code
- `TestReadingsSaysMovedOut` → fails with: the page lacks the moved-out text

## 3. Cause
- The template had one fixed text for every locked room.

## 4. Fix + proof
- Changed: `readings.List` tells the two apart (`MovedOut`), and `readings.html` shows the right text.
