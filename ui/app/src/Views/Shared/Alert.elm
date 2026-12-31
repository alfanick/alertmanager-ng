module Views.Shared.Alert exposing (annotation, annotationsButton, generatorUrlButton, graph, titleView)

import Data.GettableAlert exposing (GettableAlert)
import Dict
import Html exposing (Attribute, Html, button, i, span, td, text, th, tr)
import Html.Attributes exposing (attribute, class, title)
import Html.Events exposing (onClick)
import Time
import Utils.Date exposing (dateTimeFormat)
import Utils.Views exposing (linkifyText)
import Views.Shared.Types exposing (Msg)


annotationsButton : Maybe String -> GettableAlert -> Html Msg
annotationsButton activeAlertId alert =
    if activeAlertId == Just alert.fingerprint then
        button
            [ onClick Nothing
            , class "btn btn-outline-info border-0 active"
            ]
            [ i [ class "fa fa-minus mr-2" ] [], text "Annotations" ]

    else
        button
            [ class "btn btn-outline-info border-0"
            , onClick (Just alert.fingerprint)
            ]
            [ i [ class "fa fa-plus mr-2" ] [], text "Annotations" ]


annotation : ( String, String ) -> Html msg
annotation ( key, value ) =
    tr []
        [ th [ class "text-nowrap" ] [ text (key ++ ":") ]
        , td [ class "w-100" ] (linkifyText value)
        ]


titleView : GettableAlert -> Html msg
titleView alert =
    let
        stamp =
            dateTimeFormat alert.startsAt
    in
    span [ class "ng-meta", title ("Started " ++ stamp) ]
        [ i [ class "fa fa-clock-o mr-2" ] [], text (String.replace "T" " " (String.left 16 stamp) ++ " UTC") ]



-- The NG elements own only the link and image. Alert data still comes
-- from the existing Elm API client, including on the silence preview.


graphAttributes : GettableAlert -> List (Attribute msg)
graphAttributes alert =
    [ attribute "generator" (Maybe.withDefault "" alert.generatorURL)
    , attribute "fingerprint" alert.fingerprint
    , attribute "start" (String.fromInt (Time.posixToMillis alert.startsAt))
    , attribute "updated" (String.fromInt (Time.posixToMillis alert.updatedAt))
    , attribute "end" (String.fromInt (Time.posixToMillis alert.endsAt))
    ]


graph : Bool -> GettableAlert -> Html msg
graph compact alert =
    case alert.generatorURL of
        Just _ ->
            Html.node "ng-graph"
                ([ attribute "instance" (Dict.get "instance" alert.labels |> Maybe.withDefault "")
                 , attribute "variant"
                    (if compact then
                        "group"

                     else
                        "alert"
                    )
                 ]
                    ++ graphAttributes alert
                )
                []

        Nothing ->
            text ""


generatorUrlButton : GettableAlert -> Html msg
generatorUrlButton alert =
    case alert.generatorURL of
        Just _ ->
            Html.node "ng-source" (graphAttributes alert) []

        Nothing ->
            text ""
