module Views.AlertList.Views exposing (view)

-- Modified by Alertmanager NG for illustrated, keyboard-accessible groups.

import Data.AlertGroup exposing (AlertGroup)
import Data.GettableAlert exposing (GettableAlert)
import Dict
import Html exposing (..)
import Html.Attributes exposing (..)
import Html.Events exposing (..)
import Html.Keyed
import Html.Lazy exposing (lazy5)
import Set exposing (Set)
import Types exposing (Msg(..))
import Utils.Filter exposing (Filter)
import Utils.Types exposing (ApiData)
import Utils.Views
import Views.AlertList.AlertView as AlertView
import Views.AlertList.Groups as Groups
import Views.AlertList.Types exposing (AlertListMsg(..), Model, Tab(..))
import Views.FilterBar.Views as FilterBar
import Views.GroupBar.Views as GroupBar
import Views.ReceiverBar.Views as ReceiverBar
import Views.Shared.Alert exposing (graph, titleView)


renderCheckbox : String -> Maybe Bool -> (Bool -> AlertListMsg) -> Html Msg
renderCheckbox name setting toggle =
    label []
        [ input
            [ type_ "checkbox"
            , checked (Maybe.withDefault False setting)
            , onCheck (toggle >> MsgForAlertList)
            ]
            []
        , text name
        ]


view : Model -> Filter -> Html Msg
view { alertGroups, groupBar, filterBar, receiverBar, tab, activeId, activeGroups, expandAll } filter =
    let
        query =
            if tab == FilterTab && not (String.contains "=" filterBar.matcherText || String.contains "!" filterBar.matcherText) then
                String.toLower (String.trim filterBar.matcherText)

            else
                ""
    in
    div []
        [ div [ class "ng-controls" ]
            [ div [ class "ng-toolbar" ]
                [ div [ class "ng-input" ]
                    [ case tab of
                        FilterTab ->
                            Html.map (MsgForFilterBar >> MsgForAlertList) (FilterBar.view { showSilenceButton = True } filterBar)

                        GroupTab ->
                            Html.map (MsgForGroupBar >> MsgForAlertList) (GroupBar.view groupBar filter.customGrouping)
                    ]
                , ul [ class "nav ng-filter-tabs" ]
                    [ receiverBar
                        |> ReceiverBar.view filter.receiver
                        |> Html.map (MsgForReceiverBar >> MsgForAlertList)
                    , li []
                        [ button
                            [ class "btn btn-outline-secondary"
                            , onClick
                                (MsgForAlertList
                                    (SetTab
                                        (if tab == GroupTab then
                                            FilterTab

                                         else
                                            GroupTab
                                        )
                                    )
                                )
                            ]
                            [ text
                                (if tab == GroupTab then
                                    "Back to filter"

                                 else if filter.customGrouping then
                                    "Custom grouping"

                                 else
                                    "Group by label"
                                )
                            ]
                        ]
                    , li [] [ a [ href "#/alerts", target "_self", class "btn btn-outline-secondary" ] [ text "Clear" ] ]
                    ]
                ]
            , div [ class "ng-states" ]
                [ renderCheckbox "Active" (Just (Maybe.withDefault True filter.showActive)) ToggleActive
                , renderCheckbox "Silenced" filter.showSilenced ToggleSilenced
                , renderCheckbox "Inhibited" filter.showInhibited ToggleInhibited
                , renderCheckbox "Muted" filter.showMuted ToggleMuted
                , details []
                    [ summary [] [ text "Matcher help" ]
                    , p [] [ text "Search text in these results or enter a label matcher and press Enter. Use = to match, != to exclude, =~ for a regular expression and !~ to exclude a pattern." ]
                    ]
                ]
            ]
        , lazy5 alertGroupsView query activeId activeGroups expandAll alertGroups
        ]


matches : String -> GettableAlert -> Bool
matches query alert =
    [ alert.labels, alert.annotations ]
        |> List.concatMap Dict.toList
        |> List.any (\( key, val ) -> String.contains query (String.toLower (key ++ " " ++ val)))


alertGroupsView : String -> Maybe String -> Set Int -> Bool -> ApiData (List AlertGroup) -> Html Msg
alertGroupsView query activeId activeGroups expandAll =
    Utils.Views.apiData <|
        \groups ->
            let
                visible index group =
                    ( index
                    , if String.isEmpty query || List.any (String.toLower >> String.contains query) (group.receiver.name :: Groups.receivers group.alerts) then
                        group

                      else
                        { group | alerts = List.filter (matches query) group.alerts }
                    )

                filtered =
                    List.indexedMap visible groups |> List.filter (\( _, group ) -> not (List.isEmpty group.alerts))
            in
            div []
                [ div [ class "ng-heading" ]
                    [ h2 [] [ text "Alert groups" ]
                    , span [ class "ng-meta", attribute "aria-live" "polite" ] [ text (String.fromInt (List.length filtered) ++ " shown") ]
                    , button
                        [ class "btn btn-link", disabled (List.isEmpty filtered), onClick (MsgForAlertList (ToggleExpandAll (not expandAll))) ]
                        [ text
                            (if expandAll then
                                "Collapse all"

                             else
                                "Expand all"
                            )
                        ]
                    ]
                , if List.isEmpty filtered then
                    div [ class "ng-panel", attribute "role" "status" ] [ text "No alert groups match these filters." ]

                  else
                    div [ class "ng-groups" ]
                        (List.map (\( index, group ) -> alertGroup activeId (expandAll || Set.member index activeGroups) index group) filtered)
                ]


illustration : String -> String
illustration name =
    let
        mentions words =
            List.any (\word -> String.contains word (String.toLower name)) words
    in
    if mentions [ "disk", "storage", "filesystem", "volume" ] then
        "disk"

    else if mentions [ "database", "replica", "postgres", "sql" ] then
        "database"

    else if mentions [ "certificate", "tls", "expiry", "cert" ] then
        "key"

    else if mentions [ "latency", "slow", "time", "delay" ] then
        "clock"

    else
        "pulse"


alertGroup : Maybe String -> Bool -> Int -> AlertGroup -> Html Msg
alertGroup activeId expanded index group =
    case group.alerts of
        [] ->
            text ""

        first :: _ ->
            let
                detailId =
                    "alerts-" ++ String.fromInt index

                count =
                    List.length group.alerts

                labels =
                    Dict.toList group.labels

                alertName =
                    Dict.get "alertname" first.labels |> Maybe.withDefault "Alert"

                names =
                    List.filterMap (.labels >> Dict.get "alertname") group.alerts |> Set.fromList

                name =
                    if Set.size names > 1 then
                        receiver

                    else
                        alertName

                caption =
                    if Set.size names > 1 then
                        String.fromInt (Set.size names) ++ " alert rules"

                    else
                        Maybe.withDefault name (Dict.get "summary" first.annotations)

                description =
                    if Set.size names > 1 then
                        alertName ++ " · " ++ Maybe.withDefault "First alert in this group" (Dict.get "summary" first.annotations)

                    else
                        Maybe.withDefault "" (Dict.get "description" first.annotations)

                severity =
                    List.filterMap (.labels >> Dict.get "severity") group.alerts |> Set.fromList |> Set.toList

                receiver =
                    if group.receiver.name == "unknown" then
                        "Custom group"

                    else
                        group.receiver.name

                delivery =
                    case Groups.receivers group.alerts of
                        [] ->
                            receiver

                        names_ ->
                            String.join " · " names_
            in
            section [ class "ng-group" ]
                [ h3 []
                    [ button
                        [ class "ng-toggle"
                        , onClick (MsgForAlertList (ActiveGroups index))
                        , attribute "aria-expanded"
                            (if expanded then
                                "true"

                             else
                                "false"
                            )
                        , attribute "aria-controls" detailId
                        ]
                        [ span [ class "ng-group-top" ]
                            [ img [ src ("ng/assets/icons/" ++ illustration name ++ ".svg"), alt "", width 47, height 47 ] []
                            , span [ class "ng-group-name" ]
                                [ span [ class "ng-title" ] [ text caption ]
                                , if caption == name then
                                    text ""

                                  else
                                    span [ class "ng-meta" ] [ text name ]
                                ]
                            , span [ class "ng-severities" ] (List.map AlertView.chip severity)
                            ]
                        , span [ class "ng-row" ]
                            [ span [ class "ng-description" ] [ text description, AlertView.reading first ]
                            , if expanded then
                                text ""

                              else
                                graph True first
                            ]
                        , span [ class "ng-group-bottom" ]
                            [ span [ class "ng-count" ]
                                [ text
                                    (if expanded then
                                        "⌃ "

                                     else
                                        "⌄ "
                                    )
                                , text
                                    (if count == 1 then
                                        "1 alert"

                                     else
                                        String.fromInt count ++ " alerts"
                                    )
                                ]
                            , span [ class "ng-meta" ] [ i [ class "fa fa-envelope-o mr-2" ] [], text delivery ]
                            , titleView first
                            ]
                        ]
                    ]
                , div [ id detailId, hidden (not expanded), class "ng-detail" ]
                    (if expanded then
                        [ div [ class "ng-labels" ]
                            (List.map AlertView.labelButton labels
                                ++ List.map (\( key, val ) -> span [ class "ng-label", title "Route label" ] [ text (key ++ "=" ++ val) ]) (Dict.toList group.routeLabels)
                            )
                        , Html.Keyed.ul [ class "ng-alerts-list" ] (List.map (\alert -> ( alert.fingerprint, AlertView.view labels activeId alert )) group.alerts)
                        ]

                     else
                        []
                    )
                ]
