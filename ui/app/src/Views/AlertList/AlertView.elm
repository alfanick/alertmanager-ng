module Views.AlertList.AlertView exposing (chip, labelButton, reading, view)

import Data.GettableAlert exposing (GettableAlert)
import Dict
import Html exposing (..)
import Html.Attributes exposing (attribute, class, href, title, value)
import Html.Events exposing (onClick)
import Types exposing (Msg(..))
import Url exposing (percentEncode)
import Utils.Filter
import Utils.Types exposing (Labels)
import Views.AlertList.Types exposing (AlertListMsg(..))
import Views.FilterBar.Types as FilterBarTypes
import Views.Shared.Alert exposing (annotation, annotationsButton, generatorUrlButton, graph, titleView)
import Views.SilenceForm.Parsing exposing (newSilenceFromAlertLabels)


view : Labels -> Maybe String -> GettableAlert -> Html Msg
view labels maybeActiveId alert =
    let
        -- remove the grouping labels, and bring the alertname to front
        ungroupedLabels =
            alert.labels
                |> Dict.toList
                |> List.filter ((\b a -> List.member a b) labels >> not)
                |> List.partition (Tuple.first >> (==) "alertname")
                |> (\( a, b ) -> a ++ b)
    in
    li [ class "ng-alert" ]
        [ div [ class "ng-group-top" ]
            [ h4 [] [ text (Dict.get "instance" alert.labels |> Maybe.withDefault (Dict.get "alertname" alert.labels |> Maybe.withDefault "Alert")) ]
            , titleView alert
            , Maybe.map chip (Dict.get "severity" alert.labels) |> Maybe.withDefault (text "")
            , inhibitedIcon alert
            , mutedIcon alert
            ]
        , div [ class "ng-row" ]
            [ span [ class "ng-description" ] [ text (Maybe.withDefault "" (Dict.get "summary" alert.annotations)), reading alert ]
            , graph False alert
            ]
        , div [ class "ng-labels" ] (List.map labelButton ungroupedLabels)
        , div [ class "ng-alert-actions" ]
            [ if Dict.isEmpty alert.annotations then
                text ""

              else
                annotationsButton maybeActiveId alert |> Html.map (\msg -> MsgForAlertList (SetActive msg))
            , generatorUrlButton alert
            , linkButton alert
            , silenceButton alert
            ]
        , if maybeActiveId == Just alert.fingerprint then
            table [ class "table ng-annotations" ] [ tbody [] (List.map annotation (Dict.toList alert.annotations)) ]

          else
            text ""
        ]


chip : String -> Html msg
chip severity =
    span [ class "ng-chip", attribute "data-severity" (String.toLower severity) ] [ text severity ]


labelButton : ( String, String ) -> Html Msg
labelButton ( key, val ) =
    button
        [ class "ng-label"
        , onClick (addLabelMsg ( key, val ))
        , title "Filter by this label"
        ]
        [ text (key ++ "="), b [] [ text val ], span [] [ text " +" ] ]


addLabelMsg : ( String, String ) -> Msg
addLabelMsg ( key, value ) =
    FilterBarTypes.AddFilterMatcher False
        { key = key
        , op = Utils.Filter.Eq
        , value = value
        }
        |> MsgForFilterBar
        |> MsgForAlertList


linkButton : GettableAlert -> Html Msg
linkButton alert =
    let
        link =
            alert.labels
                |> Dict.toList
                |> List.map (\( k, v ) -> Utils.Filter.Matcher k Utils.Filter.Eq v)
                |> Utils.Filter.stringifyFilter
                |> percentEncode
                |> (++) "#/alerts?filter="
    in
    a
        [ class "btn btn-outline-info border-0"
        , href link
        ]
        [ i [ class "fa fa-link mr-2" ] []
        , text "Link"
        ]


silenceButton : GettableAlert -> Html Msg
silenceButton alert =
    case List.head alert.status.silencedBy of
        Just sId ->
            a
                [ class "btn btn-outline-danger border-0"
                , href ("#/silences/" ++ sId)
                ]
                [ i [ class "fa fa-bell-slash mr-2" ] []
                , text "Silenced"
                ]

        Nothing ->
            a
                [ class "btn btn-outline-info border-0"
                , href (newSilenceFromAlertLabels alert.labels)
                ]
                [ i [ class "fa fa-bell-slash-o mr-2" ] []
                , text "Silence"
                ]


inhibitedIcon : GettableAlert -> Html Msg
inhibitedIcon alert =
    case List.head alert.status.inhibitedBy of
        Just _ ->
            span
                [ class "btn btn-outline-danger border-0"
                ]
                [ i [ class "fa fa-eye-slash mr-2" ] []
                , text "Inhibited"
                ]

        Nothing ->
            text ""


mutedIcon : GettableAlert -> Html Msg
mutedIcon alert =
    case List.head alert.status.mutedBy of
        Just _ ->
            span
                [ class "btn btn-outline-danger border-0"
                ]
                [ i [ class "fa fa-bell-slash mr-2" ] []
                , text "Muted"
                ]

        Nothing ->
            text ""


reading : GettableAlert -> Html msg
reading alert =
    case Dict.get "value" alert.annotations of
        Just current ->
            span [ class "ng-reading" ]
                [ text current
                , case Dict.get "threshold" alert.annotations of
                    Just threshold ->
                        span [ class "ng-meta" ] [ text (" / " ++ threshold) ]

                    Nothing ->
                        text ""
                ]

        Nothing ->
            text ""
