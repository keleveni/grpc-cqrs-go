# レシピの認可: 仕様（現状）

[spec-template.md](spec-template.md) の形で、2026-12-13 時点のコードから書き起こした現状仕様。
**これは「コードがそうなっている」の記録で、「そうあるべき」ではない。** 意図と違うものは [破れ] / `未決` として残してある。
[破れ] のうち I1・I2・I6・I8・I10 は、[spec_test.go](../internal/app/recipe/command/spec_test.go) で再現を確かめた
（command 層をメモリ上のフェイクで動かしたもの。DB は使っていない）。I9 は「操作がない」ことそのもので、テスト不要。それ以外の根拠はコードを読んだ推論。

## 決定事項（2026-12-13）

現状仕様との差分。実装はまだ変えていない。`状態` 列が [破れ] のままの不変条件は、この決定で「保つべきもの」になる。

| 項目 | 決定 | 影響 |
|---|---|---|
| I1 owner の数 | **ちょうど 1 人**。共有で owner は渡せない（relation は editor だけ） | `ShareRecipe` の `owner` を `UnknownRelation` にする。I2 は「作成者 = owner」から「owner の tuple がちょうど 1 つ」に置き換える（移譲後は作成者と owner が別になるため） |
| D3 共有の解除・owner の移譲 | **両方足す**: `UnshareRecipe`（editor を外す）、`TransferOwnership`（owner を別の人に移す） | I9 が成り立つようにする。D4（最後の owner）は、owner を外す手段が移譲だけなので起きない |
| A4 削除 | **範囲外**。`PermDelete` も仕様から外す | A4 は決着。コードの `PermDelete` は未使用のまま残っているので、消すかは別に決める |
| I10 共有先の存在 | **確認する**。存在しないユーザーは NotFound 系のエラー | `ShareRecipe` と `TransferOwnership` の両方。エラーの順序は契約に書く |

Lean に写して見つかった追加の決定（[rebac-lean の Ops.lean](../../../../../rebac-lean/RebacLean/Ops.lean)、ローカルのみ）:
ユーザーごとのロールは高々 1 つにする。ロールを持つ人への共有（owner への editor の共有を含む）は拒否する。
今のコードは relation が違えば通すので、これも I1 を破る経路になる（owner に editor を足して tuple が 2 つになる）。契約への反映は未。

### 追加の決定（同日）

| 項目 | 決定 | 影響 |
|---|---|---|
| I6 エラー順序 | **権限確認を先にする**。権限のない人には、存在しないレシピと区別できない | `UpdateRecipe` を PermissionDenied → NotFound の順に直す。I6 は [成立] を目指す |
| I8 書き戻しの競合 | **更新する列だけ書く**。`UpdateRecipe` は title・description、`ChangeVisibility` は visibility だけを UPDATE する | SQL を 2 本に分ける。列が別なので、互いの変更を戻さない。同じ列の同時更新は後勝ち（許容） |
| I2 原子性 | **1 つのトランザクション**。`CreateRecipe` は recipe と owner の tuple を同時に書く。`TransferOwnership` も同じ | `Storage` がトランザクションを扱えるように設計を変える |
| 移譲後の元 owner | **editor にする** | 契約の仮置きを確定。Lean の `transfer` と一致 |

まだ決めていないこと: B3（不正な tuple が一覧を止める）、`UnshareRecipe` の冪等性、移譲先が存在しないときのエラー名。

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
| I1 | どの操作の後でも、各レシピの owner はちょうど 1 人 | **[破れ]** | `ShareRecipe(relation=owner)` で 2 人以上になる。同じユーザーに editor と owner の両方も付く |
| I2 | 各レシピで、作成者は owner である | **[破れ]** | `CreateRecipe` は recipe と tuple を別々に書く。tuple の書き込みが失敗すると owner のいないレシピが残る |
| I3 | `Get` で見えるレシピは `List`（全ページ）に出る。逆も成り立つ | [成立]（Lean で証明済み: rebac-lean の `List.lean`。公開範囲が link でないとき） | どちらも「public または edit 権限あり」で、edit 権限の relation 集合を共有する |
| I4 | edit 権限・share・manage は公開範囲に依存しない | [成立] | 権限は tuple だけで決まる |
| I5 | share と manage を持つのは owner だけ | [成立] | `permissionRelations` |
| I6 | 閲覧できないレシピは、存在しないレシピと外から区別できない | **[破れ]** | `UpdateRecipe` は存在確認が先で、権限のない人にも存在が分かる |
| I7 | edit 権限を持てば閲覧できる | [成立] | edit 権限 ⇒ SQL の `can_edit` が真 |
| I8 | `UpdateRecipe` が変えるのは title と description だけ | **[破れ]** | visibility も書き戻すので、同時の `ChangeVisibility` が古い値に戻される |
| I9 | 付けた権限は取り消せる | **[破れ]** | tuple を消す操作がない（`DeleteTuple` は未使用） |
| I10 | 存在しないユーザーに権限を付けられない | **[破れ]** | `targetUserID` を確かめていない。tuple に外部キーもない |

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

不変条件への影響: I2: 途中失敗で破る
原子性:   recipe の書き込みと tuple の書き込みは別々。トランザクションなし。
          tuple が失敗すると、owner のいない recipe が残る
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
          ※ 実装は visibility も取得した値で書き戻す（I8）

エラー（返す順）:
  1. NotFound          — recipe が存在しない
  2. PermissionDenied  — edit 権限がない
  ※ 順序が他の操作と逆（I6）。権限のない人に存在が分かる

不変条件への影響: I6, I8 を破る
原子性:   取得 → 判定 → 更新の 3 手。ロックなし
並行:     同時に ChangeVisibility が走ると、visibility が古い値に戻る
未決:     この順序は意図か。Update は visibility を触らない形にするか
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
          ※ 実装は取得したレシピ全体を書き戻す

エラー（返す順）:
  1. InvalidVisibility — 不正な値
  2. PermissionDenied  — owner でない（recipe が存在しない場合も同じ）
  3. NotFound          — owner だが recipe が存在しない
  ※ 2 が 3 より先: 存在を権限のない人に見せない

不変条件への影響: I6 を保つ。I8（Update との競合）に関わる
原子性:   取得 → 更新の 2 手。ロックなし。title / description を同時に更新されると、古い値に戻る
並行:     UpdateRecipe との競合（上記）
未決:     visibility だけを更新する形にするか
```

### ShareRecipe(actor, recipe, target, relation)

```
目的:     recipe を target に relation で共有する
権限:     share（owner だけ）

事前条件: relation ∈ {owner, editor}
          actor が owner
          recipe が存在する
事後条件: tuple (recipe, relation, target) が 1 つ増える。ほかは変わらない

エラー（返す順）:
  1. UnknownRelation   — relation が owner / editor でない
  2. PermissionDenied  — owner でない（recipe が存在しない場合も同じ）
  3. NotFound          — owner だが recipe が存在しない
  4. AlreadyExists     — 同じ (recipe, relation, target) がある

不変条件への影響: I1 を破る（relation=owner を渡せる）。I10 を破る（target を確かめない）
決定済みの変更: relation は editor だけにする（owner は UnknownRelation）。target の存在を確かめる
原子性:   tuple の書き込み 1 回
並行:     同じ共有の同時実行は unique 制約で片方が AlreadyExists
未決:     relation=owner を共有で渡してよいか。target の存在確認。editor を持つ人に owner を足したら editor は残すか
```

---

### UnshareRecipe(actor, recipe, target)  ※新規（決定済み・未実装）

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
  3. NotShared        — target が editor でない（owner を指した場合も含む）
  ※ 3 の名前と、owner を指したときに別のエラーにするかは未決

不変条件への影響: I1 を保つ（owner の tuple は消えない）。I9 を満たす
原子性:   tuple の削除 1 回
並行:     同じ解除の同時実行は、片方が NotShared になる
未決:     解除済みを成功（冪等）にするか NotShared にするか
```

### TransferOwnership(actor, recipe, newOwner)  ※新規（決定済み・未実装）

```
目的:     owner を newOwner に移す
権限:     manage（owner だけ）

事前条件: actor が owner
          recipe が存在する
          newOwner が存在するユーザー（I10）
          newOwner ≠ actor
事後条件: owner の tuple が (recipe, owner, actor) から (recipe, owner, newOwner) に変わる
          元 owner は editor になる
          newOwner がもともと editor なら、その editor の tuple は消える（owner と editor を併せ持たない）
          recipes の作成者は変わらない

エラー（返す順）:
  1. PermissionDenied — owner でない（recipe が存在しない場合も同じ）
  2. NotFound         — owner だが recipe が存在しない
  3. NotFound(user)   — newOwner が存在しない（recipe の NotFound と区別するか未決）
  4. InvalidArgument  — newOwner = actor

不変条件への影響: I1 を保つ（移譲の前後で owner はちょうど 1 人）
原子性:   **1 つのトランザクションにする必要がある**。owner の tuple を消してから足す間に、owner が 0 人になる瞬間がある。
          別々に書くと、途中の失敗で owner のいないレシピが残る（I2 と同じ問題）
並行:     同時の移譲は、片方が PermissionDenied になる（actor が owner でなくなるため）。トランザクションの分離レベルに依存する
未決:     元 owner を editor にするか外すか。再現テストの方針（途中失敗・並行）
```

## 2. 範囲外・未対応（判断が要るもの）

| ID | 内容 | 状態 |
|---|---|---|
| A4 | レシピの削除。delete 権限は定義されているが操作がない | 範囲外（決定済み） |
| D3 | 共有の解除、owner の移譲 | 決定済み: 足す（下の契約） |
| D4 | 最後の owner を外せるか | 解消: owner を外す手段が移譲だけなので起きない |
| A5 | 閲覧だけを許す relation（viewer）。以前入れて外した | 範囲外（commit 2619dab, c4cf106） |
| B3 | 不正な tuple が一覧を止める | 未決 |

## 3. 次にやること

1. （済）[破れ] の再現。I8 は DB でも起きるかを、実 DB のテストで確かめる余地がある（`UpdateRecipe` の SQL が 3 列とも書くことは確認済み）
2. 未決（A4, D3, D4, I10）の方針を決める。決まらないと I1 を「何を保つべきか」として書けない
3. 0.2 の状態と 0.3 の不変条件を、`rebac-lean` に（レシピの語を使わずに）写す
