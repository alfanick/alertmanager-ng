module Views.AlertList.Groups exposing (merge, receivers)

{-| Show every alert once. Alertmanager returns one group per matching route, so
an alert with several delivery methods arrives several times.
-}

import Data.AlertGroup exposing (AlertGroup)
import Data.GettableAlert exposing (GettableAlert)
import Set exposing (Set)


{-| Keep each alert in its smallest group and drop groups that become empty.
Groups that a route mutes come last, so an alert that is still delivered
elsewhere does not look muted. The original order stays.
-}
merge : List AlertGroup -> List AlertGroup
merge groups =
    groups
        |> List.indexedMap Tuple.pair
        |> List.sortBy (\( _, group ) -> ( mutedRank group, List.length group.alerts ))
        |> List.foldl keepNew ( Set.empty, [] )
        |> Tuple.second
        |> List.sortBy Tuple.first
        |> List.map Tuple.second


mutedRank : AlertGroup -> Int
mutedRank group =
    if List.any (.status >> .mutedBy >> List.isEmpty) group.alerts then
        0

    else
        1


keepNew : ( Int, AlertGroup ) -> ( Set String, List ( Int, AlertGroup ) ) -> ( Set String, List ( Int, AlertGroup ) )
keepNew ( index, group ) ( seen, kept ) =
    case List.filter (\alert -> not (Set.member alert.fingerprint seen)) group.alerts of
        [] ->
            ( seen, kept )

        alerts ->
            ( List.foldl (.fingerprint >> Set.insert) seen alerts
            , ( index, { group | alerts = alerts } ) :: kept
            )


{-| Names of all receivers that get at least one of these alerts.
-}
receivers : List GettableAlert -> List String
receivers alerts =
    List.concatMap .receivers alerts
        |> List.map .name
        |> Set.fromList
        |> Set.toList
