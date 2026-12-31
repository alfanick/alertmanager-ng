module AlertGroups exposing (testMerge)

import Data.AlertGroup exposing (AlertGroup)
import Data.AlertStatus exposing (State(..))
import Data.GettableAlert exposing (GettableAlert)
import Dict
import Expect
import Test exposing (..)
import Time
import Views.AlertList.Groups as Groups


alert : String -> List String -> List String -> GettableAlert
alert fingerprint receivers mutedBy =
    { labels = Dict.singleton "alertname" fingerprint
    , generatorURL = Nothing
    , annotations = Dict.empty
    , receivers = List.map (\name -> { name = name }) receivers
    , fingerprint = fingerprint
    , startsAt = Time.millisToPosix 0
    , updatedAt = Time.millisToPosix 0
    , endsAt = Time.millisToPosix 0
    , status = { state = Active, silencedBy = [], inhibitedBy = [], mutedBy = mutedBy }
    }


group : String -> List GettableAlert -> AlertGroup
group receiver alerts =
    { labels = Dict.empty, routeLabels = Dict.empty, receiver = { name = receiver }, alerts = alerts }


shape : List AlertGroup -> List ( String, List String )
shape =
    Groups.merge >> List.map (\g -> ( g.receiver.name, List.map .fingerprint g.alerts ))


testMerge : Test
testMerge =
    let
        all =
            [ "gitlab", "ordinary", "speaker" ]

        a =
            alert "a" all []

        b =
            alert "b" all []
    in
    describe "merge"
        [ test "should show an alert with three delivery methods once" <|
            \() ->
                shape [ group "ordinary" [ a, b ], group "gitlab" [ a ], group "speaker" [ a ], group "gitlab" [ b ], group "speaker" [ b ] ]
                    |> Expect.equal [ ( "gitlab", [ "a" ] ), ( "gitlab", [ "b" ] ) ]
        , test "should keep the alerts that no smaller group covers" <|
            \() ->
                shape [ group "ordinary" [ a, b ], group "gitlab" [ a ] ]
                    |> Expect.equal [ ( "ordinary", [ "b" ] ), ( "gitlab", [ "a" ] ) ]
        , test "should leave separate groups unchanged" <|
            \() ->
                shape [ group "ordinary" [ a ], group "ordinary" [ b ] ]
                    |> Expect.equal [ ( "ordinary", [ "a" ] ), ( "ordinary", [ "b" ] ) ]
        , test "should prefer a group that is not muted" <|
            \() ->
                [ group "speaker" [ alert "a" all [ "night" ] ], group "ordinary" [ a, b ] ]
                    |> shape
                    |> Expect.equal [ ( "ordinary", [ "a", "b" ] ) ]
        , test "should name every receiver once" <|
            \() ->
                Groups.receivers [ a, b ]
                    |> Expect.equal all
        ]
