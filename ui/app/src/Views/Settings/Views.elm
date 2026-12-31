module Views.Settings.Views exposing (view)

import Html exposing (..)
import Html.Attributes exposing (attribute, checked, class, for, id, type_, value)
import Html.Events exposing (..)
import Utils.DateTimePicker.Utils exposing (FirstDayOfWeek(..))
import Views.Settings.Types exposing (Model, SettingsMsg(..))


view : Model -> Html SettingsMsg
view model =
    div []
        [ h2 [ class "ng-heading" ] [ text "Appearance" ]
        , div [ class "ng-themes" ]
            [ theme "system" "System" "Follow this device"
            , theme "light" "Light" "Warm paper"
            , theme "dark" "Dark" "Forest ink"
            ]
        , h2 [ class "ng-heading" ] [ text "Grafana" ]
        , Html.node "ng-graph-settings" [ class "ng-panel" ] []
        , h2 [ class "ng-heading" ] [ text "Silence defaults" ]
        , fieldset [ class "ng-panel" ]
            [ legend [] [ text "First day of the week" ]
            , div [ class "ng-states" ]
                [ radio "Monday" (model.firstDayOfWeek == Monday) UpdateFirstDayOfWeek
                , radio "Sunday" (model.firstDayOfWeek == Sunday) UpdateFirstDayOfWeek
                , radio "Saturday" (model.firstDayOfWeek == Saturday) UpdateFirstDayOfWeek
                ]
            , small [ class "form-text text-muted" ]
                [ text "Changes are saved in this browser." ]
            ]
        ]


theme : String -> String -> String -> Html msg
theme mode name description =
    button [ type_ "button", attribute "data-mode-button" mode ]
        [ span [ class "ng-swatch", attribute "aria-hidden" "true" ] [ text "Aa" ]
        , span [] [ strong [] [ text name ], small [] [ text description ] ]
        ]


radio : String -> Bool -> (String -> msg) -> Html msg
radio radioValue isChecked msg =
    div [ class "mt-1 ml-1 custom-control custom-radio" ]
        [ input
            [ type_ "radio"
            , id radioValue
            , class "custom-control-input"
            , checked isChecked
            , value radioValue
            , onInput msg
            ]
            []
        , label [ class "custom-control-label", for radioValue ] [ text radioValue ]
        ]
