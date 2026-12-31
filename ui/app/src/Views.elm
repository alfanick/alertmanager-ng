module Views exposing (title, view)

import Data.AlertStatus
import Dict
import Html exposing (Html, a, div, h1, img, main_, p, text)
import Html.Attributes exposing (alt, class, height, href, id, src, target, width)
import Types exposing (Model, Msg(..), Route(..))
import Utils.Filter exposing (emptySilenceFormGetParams)
import Utils.Types exposing (ApiData(..))
import Utils.Views
import Views.AlertList.Views as AlertList
import Views.NavBar.Views exposing (navBar, section)
import Views.NotFound.Views as NotFound
import Views.Settings.Views as SettingsView
import Views.SilenceForm.Views as SilenceForm
import Views.SilenceList.Views as SilenceList
import Views.SilenceView.Views as SilenceView
import Views.Status.Views as Status


view : Model -> Html Msg
view model =
    div []
        [ navBar model.route
        , main_ [ id "main", class ("ng-app ng-" ++ section model.route) ]
            [ hero model, currentView model ]
        ]


title : Route -> String
title route =
    case route of
        SettingsRoute ->
            "Settings"

        StatusRoute ->
            "Status"

        SilenceViewRoute _ ->
            "Silence details"

        SilenceListRoute _ ->
            "Silences"

        SilenceFormNewRoute _ ->
            "New silence"

        SilenceFormEditRoute _ ->
            "Edit silence"

        NotFoundRoute ->
            "Page not found"

        _ ->
            "Alerts"


hero : Model -> Html msg
hero model =
    let
        newSilence =
            a [ class "btn btn-primary", href "#/silences/new" ] [ text "+ New silence" ]

        back =
            a [ class "btn btn-outline-info", href "#/silences" ] [ text "All silences" ]

        alertSummary =
            case model.alertList.alertGroups of
                Success groups ->
                    let
                        alerts =
                            -- Routes with continue can deliver one alert to several groups.
                            groups
                                |> List.concatMap .alerts
                                |> List.map (\alert -> ( alert.fingerprint, alert ))
                                |> Dict.fromList
                                |> Dict.values

                        suppressed =
                            List.filter (\a -> a.status.state == Data.AlertStatus.Suppressed) alerts |> List.length

                        count =
                            List.length groups
                    in
                    String.fromInt (List.length alerts - suppressed)
                        ++ " active across "
                        ++ String.fromInt count
                        ++ (if count == 1 then
                                " group"

                            else
                                " groups"
                           )
                        ++ " · "
                        ++ String.fromInt suppressed
                        ++ " suppressed in this view"

                _ ->
                    "Review alerts by receiver and label."

        ( mark, description, action ) =
            case model.route of
                SettingsRoute ->
                    ( "gear", "Set your appearance, graph links and silence preferences.", text "" )

                StatusRoute ->
                    ( "pulse", "Cluster peers, build details and the running configuration.", a [ class "btn btn-outline-info", href "ui/#/config", target "_self" ] [ text "View configuration" ] )

                SilenceViewRoute _ ->
                    ( "quiet", "Check the matchers, schedule and affected alerts.", back )

                SilenceListRoute _ ->
                    ( "quiet", "Review active, pending and expired notification windows.", newSilence )

                SilenceFormNewRoute _ ->
                    ( "quiet", "Choose which notifications to pause and for how long.", back )

                SilenceFormEditRoute _ ->
                    ( "quiet", "Review the matchers and adjust the notification window.", back )

                NotFoundRoute ->
                    ( "bell", "This page could not be found.", a [ href "#/alerts" ] [ text "View alerts" ] )

                _ ->
                    ( "bell", alertSummary, newSilence )
    in
    div [ class "ng-hero" ]
        [ img [ src ("ng/assets/icons/" ++ mark ++ ".svg"), alt "", width 102, height 102 ] []
        , div [] [ p [ class "ng-kicker" ] [ text "Observability" ], h1 [] [ text (title model.route) ], p [] [ text description ] ]
        , action
        ]


currentView : Model -> Html Msg
currentView model =
    case model.route of
        SettingsRoute ->
            SettingsView.view model.settings |> Html.map MsgForSettings

        StatusRoute ->
            Status.view model.status

        SilenceViewRoute _ ->
            SilenceView.view model.silenceView

        AlertsRoute filter ->
            AlertList.view model.alertList filter

        SilenceListRoute _ ->
            SilenceList.view model.silenceList

        SilenceFormNewRoute getParams ->
            SilenceForm.view Nothing getParams model.defaultCreator model.silenceForm |> Html.map MsgForSilenceForm

        SilenceFormEditRoute silenceId ->
            SilenceForm.view (Just silenceId) emptySilenceFormGetParams "" model.silenceForm |> Html.map MsgForSilenceForm

        TopLevelRoute ->
            Utils.Views.loading

        NotFoundRoute ->
            NotFound.view
