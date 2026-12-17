# レシピの認可: 仕様

[spec-template.md](spec-template.md) の形で、2026-12-13 時点のコードから書き起こし、同日に決めた方針で実装を直した仕様。
不変条件の [破れ] は、直す前のコードで [spec_test.go](../internal/app/recipe/command/spec_test.go) に再現した。いまは同じテストが「破れないこと」を確かめる。
このテストは command 層をメモリ上のフェイクで動かすもので、**DB は使っていない**（トランザクションと列ごとの UPDATE の SQL は、実 DB では確かめていない）。

## 決定事項（2026-12-13）

現状仕様との差分。**実装済み**（下の不変条件の状態欄を参照）。

| 項目 | 決定 | 影響 |
|---|---|---|
| I1 owner の数 | **ちょうど 1 人**。共有で owner は渡せない（relation は editor だけ） | `ShareRecipe` の `owner` を `UnknownRelation` にする。I2 は「作成者 = owner」から「owner の tuple がちょうど 1 つ」に置き換える（移譲後は作成者と owner が別になるため） |
| D3 共有の解除・owner の移譲 | **両方足す**: `UnshareRecipe`（editor を外す）、`TransferOwnership`（owner を別の人に移す） | I9 が成り立つようにする。D4（最後の owner）は、owner を外す手段が移譲だけなので起きない |
| A4 削除 | **範囲外**。`PermDelete` も仕様から外す | A4 は決着。コードの `PermDelete` は未使用のまま残っているので、消すかは別に決める |
| I10 共有先の存在 | **確認する**。存在しないユーザーは NotFound 系のエラー | `ShareRecipe` と `TransferOwnership` の両方。エラーの順序は契約に書く |

Lean に写して見つかった追加の決定（別リポジトリ rebac-lean の `RebacLean/Ops.lean`、ローカルのみ）:
ユーザーごとのロールは高々 1 つにする。ロールを持つ人への共有（owner への editor の共有を含む）は拒否する。
今のコードは relation が違えば通すので、これも I1 を破る経路になる（owner に editor を足して tuple が 2 つになる）。契約への反映は未。

### 追加の決定（同日）

| 項目 | 決定 | 影響 |
|---|---|---|
| I6 エラー順序 | **権限確認を先にする**。権限のない人には、存在しないレシピと区別できない | `UpdateRecipe` を PermissionDenied → NotFound の順に直す。I6 は [成立] を目指す |
| I8 書き戻しの競合 | **更新する列だけ書く**。`UpdateRecipe` は title・description、`ChangeVisibility` は visibility だけを UPDATE する | SQL を 2 本に分ける。列が別なので、互いの変更を戻さない。同じ列の同時更新は後勝ち（許容） |
| I2 原子性 | **1 つのトランザクション**。`CreateRecipe` は recipe と owner の tuple を同時に書く。`TransferOwnership` も同じ | `Storage` がトランザクションを扱えるように設計を変える |
| 移譲後の元 owner | **editor にする** | 契約の仮置きを確定。Lean の `transfer` と一致 |

実装で決めたこと: `UnshareRecipe` は解除済みなら NotShared（冪等にしない）。移譲先が存在しないときは TargetUserNotFound、自分への移譲は SameOwner。
まだ決めていないこと: B3（不正な tuple が一覧を止める）、DB に (recipe, user) の一意制約を足すか。

## 0. 全体

### 0.1 用語

| 用語 | 定義 | 備考 |
|---|---|---|
| ユーザー | 認証済みの `userID`（文字列） | 存在確認は操作側ではしない |
| レシピ | `recipes` の 1 行（id, 作成者, title, description, visibility） | |
| 作成者 | `recipes.user_id`。作成時の操作者。以後変わらない | **owner とは別の概念** |
| owner | レシピに対し relation=owner の tuple を持つユーザー | 作成者と一致するとは限らない（D2） |
| editor | relation=editor の tuple を持つユーザー | |
| edit 権限 | editor または owner であること | |
| 公開範囲 | visibility ∈ {public, private} | 閲覧だけに効く。編集には効かない |
| 閲覧できる | public、または edit 権限を持つ | 閲覧だけの relation（viewer）はない（範囲外） |

### 0.2 状態

```
State = {
  recipes: RecipeID ↦ { creator: UserID, title, description, visibility ∈ {public, private} },
  tuples:  Set<(RecipeID, Relation, UserID)>      Relation ∈ {owner, editor}
}
```

tuple は (RecipeID, Relation, UserID) で一意（同じ組は 2 つ持てない）。tuple に users への外部キーはない。

### 0.3 不変条件

| ID | 文 | 状態 | 根拠・反例 |
|---|---|---|---|
| I1 | どの操作の後でも、各レシピの owner はちょうど 1 人 | [成立]（実装済み） | `NewShareableRelation` が owner を拒否する。ロールを持つ人への共有は AlreadyExists。移譲は 1 つのトランザクション。`TestSpec_I1_*`、Lean の `reachable_inv`。DB に「(object, user) で一意」の制約はないので、同じユーザーへの同時の共有は競合しうる |
| I2 | 各レシピに、owner の tuple がちょうど 1 つある（作成直後は作成者。移譲後は作成者と別になりうる） | [成立]（実装済み。ただし文を「owner の tuple がちょうど 1 つ」に置き換えた） | `CreateWithOwner` が recipe と tuple を 1 つのトランザクションで書く。移譲後は作成者と owner が別になる。トランザクションは実 DB では未確認 |
| I3 | `Get` で見えるレシピは `List`（全ページ）に出る。逆も成り立つ | [成立]（Lean で証明済み: rebac-lean の `List.lean`。公開範囲が link でないとき） | どちらも「public または edit 権限あり」で、edit 権限の relation 集合を共有する |
| I4 | edit 権限・share・manage は公開範囲に依存しない | [成立] | 権限は tuple だけで決まる |
| I5 | share と manage を持つのは owner だけ | [成立] | `permissionRelations` |
| I6 | 閲覧できないレシピは、存在しないレシピと外から区別できない | [成立]（実装済み） | `UpdateRecipe` も権限確認が先。`TestSpec_I6_*` |
| I7 | edit 権限を持てば閲覧できる | [成立] | edit 権限 ⇒ SQL の `can_edit` が真 |
| I8 | `UpdateRecipe` が変えるのは title と description だけ | [成立]（実装済み） | `UPDATE` を列ごとに分けた（`UpdateRecipeContent` / `UpdateRecipeVisibility`）。`TestSpec_I8_*`。同じ列の同時更新は後勝ち（許容）|
| I9 | 付けた権限は取り消せる | [成立]（実装済み） | `UnshareRecipe`（editor を外す）と `TransferOwnership`（owner を移す）を足した。`TestSpec_Unshare`・`TestSpec_Transfer`|
| I10 | 存在しないユーザーに権限を付けられない | [成立]（実装済み） | `ShareRecipe`・`TransferOwnership` が `users.Exists` で確かめる。`TestSpec_I10_*`|

### 0.4 判定表

結果は「許可 / 拒否」。拒否のエラーは各操作の契約を参照。「—」は条件が結果に影響しないこと。

| 操作 | ロール | 公開範囲 | 結果 | エラー |
|---|---|---|---|---|
| Create | 認証済みの任意のユーザー | — | 許可 | — |
| Get | owner / editor | public / private | 許可 | — |
| Get | 権限なし | public | 許可 | — |
| Get | 権限なし | private | 拒否 | NotFound |
| List | owner / editor | public / private | その人が閲覧できるものだけ載る | — |
| Update | owner / editor | — | 許可 | — |
| Update | 権限なし | — | 拒否 | PermissionDenied（存在しなければ NotFound が先） |
| ChangeVisibility | owner | — | 許可 | — |
| ChangeVisibility | editor / 権限なし | — | 拒否 | PermissionDenied |
| Share | owner | — | 許可 | — |
| Share | editor / 権限なし | — | 拒否 | PermissionDenied |
| Delete / 共有の解除 / owner の移譲 | — | — | 操作がない | 範囲外か未決（A4, D3） |

---

## 1. 操作の契約

### CreateRecipe(actor, title, description)

```
目的:     actor を owner とする private なレシピを作る
権限:     認証済みであること

事前条件: actor が存在するユーザー（recipes.user_id の外部キー）
事後条件: recipes に新しい行（作成者 = actor、visibility = private）
          tuples に (新しい recipe, owner, actor)
          ほかは変わらない

エラー:   ドメインのエラーは返さない。永続化の失敗は内部エラー
          （actor が users にいない場合も外部キー違反の内部エラー）

不変条件への影響: I2 を保つ
原子性:   recipe の書き込みと owner の tuple の書き込みは 1 つのトランザクション（`CreateWithOwner`）。
          どちらかが失敗すると、どちらも残らない
並行:     id は UUIDv7 で衝突しない
未決:     title / description の検証（空・長さ）は handler に任せているか
```

### UpdateRecipe(actor, recipe, title, description)

```
目的:     title と description を書き換える
権限:     edit（editor / owner）

事前条件: recipe が存在する
          actor が edit 権限を持つ
事後条件: recipe の title と description が置き換わる
          visibility など、ほかの列は変わらない（title と description の 2 列だけを UPDATE する）

エラー（返す順）:
  1. PermissionDenied  — edit 権限がない（recipe が存在しない場合も同じ）
  2. NotFound          — edit 権限はあるが recipe が存在しない
  ※ 権限確認が先（I6）。ほかの操作と同じ順序

不変条件への影響: I6, I8 を保つ
原子性:   判定 → 取得 → 更新の 3 手。ロックなし
並行:     同時に ChangeVisibility が走っても、visibility は戻らない（列が別）。同じ列の同時更新は後勝ち
未決:     なし
```

### GetRecipe(actor, recipe)

```
目的:     actor が閲覧できるレシピと作成者の情報を返す
権限:     閲覧（public、または edit 権限）

事前条件: なし
事後条件: 状態は変わらない

エラー:
  1. NotFound — 存在しない、または閲覧できない（同じエラー）
  ※ 作成者が users に存在しない場合は行が落ちるが、外部キーで起きない

不変条件への影響: I3, I6, I7 を保つ
原子性:   edit 権限の判定（tuple）と取得（SQL）は別クエリ。間に権限が変わると、判定は古い
並行:     読み取りのみ
未決:     判定と取得の間の変更をどこまで許すか
```

### ListRecipes(actor, after, limit)

```
目的:     actor が閲覧できるレシピを新しい順に最大 limit 件返す
権限:     閲覧（public、または edit 権限）

事前条件: after が空、または UUID として読める
事後条件: 状態は変わらない。after より古いものを id の降順で返す。次のページがあれば Next を返す

エラー:
  1. ErrInvalidCursor — after が読めない
  ※ tuple の object_id が UUID として読めないと、一覧全体が内部エラー（B3）

不変条件への影響: I3 を保つ
原子性:   edit 権限の ID 一覧（tuple）と取得（SQL）は別クエリ
並行:     ページをまたぐ間の追加・削除・権限の変更は、そのページの内容にだけ反映される
未決:     B3 の扱い（不整合の tuple を飛ばすか）、limit の上限
```

### ChangeVisibility(actor, recipe, visibility)

```
目的:     公開範囲を変える
権限:     manage（owner だけ）

事前条件: visibility ∈ {public, private}
          actor が owner
          recipe が存在する
事後条件: recipe の visibility が置き換わる。ほかは変わらない
          title と description など、ほかの列は変わらない（visibility の 1 列だけを UPDATE する）

エラー（返す順）:
  1. InvalidVisibility — 不正な値
  2. PermissionDenied  — owner でない（recipe が存在しない場合も同じ）
  3. NotFound          — owner だが recipe が存在しない
  ※ 2 が 3 より先: 存在を権限のない人に見せない

不変条件への影響: I6, I8 を保つ
原子性:   判定 → 取得 → 更新の 3 手。ロックなし
並行:     同時に UpdateRecipe が走っても、title / description は戻らない（列が別）。同じ列の同時更新は後勝ち
未決:     なし
```

### ShareRecipe(actor, recipe, target, relation)

```
目的:     recipe を target に relation で共有する
権限:     share（owner だけ）

事前条件: relation = editor（owner は渡せない）
          actor が owner
          recipe が存在する
          target が存在するユーザー
          target がこの recipe に何の relation も持たない
事後条件: tuple (recipe, editor, target) が 1 つ増える。ほかは変わらない

エラー（返す順）:
  1. UnknownRelation    — relation が editor でない（owner を含む）
  2. PermissionDenied   — owner でない（recipe が存在しない場合も同じ）
  3. NotFound           — owner だが recipe が存在しない
  4. TargetUserNotFound — target のユーザーが存在しない
  5. AlreadyExists      — target がすでにこの recipe に relation を持つ（owner 自身を含む）

不変条件への影響: I1, I10 を保つ
原子性:   「target が relation を持たない」の確認と tuple の書き込みは別々。
          DB の unique 制約は (recipe, relation, user) なので、同じユーザーへの別の relation の同時の共有は競合しうる
並行:     同じ共有の同時実行は unique 制約で片方が AlreadyExists
未決:     DB に (recipe, user) の一意制約を足すか（要マイグレーション。既存データに 2 つ持つ人がいないかの確認が要る）
```

---

### UnshareRecipe(actor, recipe, target)  ※新規（実装済み）

```
目的:     target の editor の共有を外す
権限:     share（owner だけ）

事前条件: actor が owner
          recipe が存在する
          target が recipe の editor である
          target ≠ owner（owner を外す手段は TransferOwnership だけ）
事後条件: tuple (recipe, editor, target) が 1 つ減る。ほかは変わらない

エラー（返す順）:
  1. PermissionDenied — owner でない（recipe が存在しない場合も同じ）
  2. NotFound         — owner だが recipe が存在しない
  3. NotShared        — target が editor でない（共有されていない場合と、owner を指した場合）

不変条件への影響: I1 を保つ（owner の tuple は消えない）。I9 を満たす
原子性:   tuple の削除 1 回
並行:     同じ解除の同時実行は、片方が NotShared になる
決めたこと: 解除済みは NotShared（冪等にはしない）。owner を指したときも NotShared
未決:     なし
```

### TransferOwnership(actor, recipe, newOwner)  ※新規（実装済み）

```
目的:     owner を newOwner に移す
権限:     manage（owner だけ）

事前条件: actor が owner
          recipe が存在する
          newOwner が存在するユーザー（I10）
          newOwner ≠ actor
事後条件: owner の tuple が (recipe, owner, actor) から (recipe, owner, newOwner) に変わる
          元 owner は editor になる（決定済み）
          newOwner がもともと editor なら、その editor の tuple は消える（owner と editor を併せ持たない）
          recipes の作成者は変わらない

エラー（返す順）:
  1. PermissionDenied — owner でない（recipe が存在しない場合も同じ）
  2. NotFound         — owner だが recipe が存在しない
  3. TargetUserNotFound — newOwner が存在しない（recipe の NotFound とはエラーの名前を分けた）
  4. SameOwner          — newOwner = actor

不変条件への影響: I1 を保つ（移譲の前後で owner はちょうど 1 人）
原子性:   1 つのトランザクション（`TransferOwner`）。owner の tuple を消す・newOwner の tuple を消す・owner と editor を足す、を一度に行う。
          owner の tuple を消せなければ（0 行）PermissionDenied にして何も変えない
並行:     同時の移譲は、後から来たほうが owner の tuple の行ロックを待ち、0 行になって PermissionDenied になる
未決:     トランザクションと並行の挙動は、実 DB では確かめていない（フェイクの契約のみ）
```

## 2. 範囲外・未対応（判断が要るもの）

| ID | 内容 | 状態 |
|---|---|---|
| A4 | レシピの削除。delete 権限は定義されているが操作がない | 範囲外（決定済み） |
| D3 | 共有の解除、owner の移譲 | 実装済み（`UnshareRecipe`・`TransferOwnership`） |
| D4 | 最後の owner を外せるか | 解消: owner を外す手段が移譲だけなので起きない |
| A5 | 閲覧だけを許す relation（viewer）。以前入れて外した | 範囲外（commit 2619dab, c4cf106） |
| B3 | 不正な tuple が一覧を止める | 未決 |

## 3. 次にやること

1. （済）[破れ] の再現。I8 は DB でも起きるかを、実 DB のテストで確かめる余地がある（`UpdateRecipe` の SQL が 3 列とも書くことは確認済み）
2. 未決（A4, D3, D4, I10）の方針を決める。決まらないと I1 を「何を保つべきか」として書けない
3. 0.2 の状態と 0.3 の不変条件を、`rebac-lean` に（レシピの語を使わずに）写す
