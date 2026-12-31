module Views.NavBar.Views exposing (navBar, section)

-- Modified by Alertmanager NG to share one header across both UIs and delivery.

import Html exposing (Html)
import Html.Attributes exposing (attribute)
import Types exposing (Route(..))


navBar : Route -> Html msg
navBar route =
    Html.node "ng-header" [ attribute "section" (section route) ] []


section : Route -> String
section route =
    case route of
        SettingsRoute ->
            "settings"

        StatusRoute ->
            "status"

        SilenceListRoute _ ->
            "silences"

        SilenceFormNewRoute _ ->
            "silences"

        SilenceFormEditRoute _ ->
            "silences"

        SilenceViewRoute _ ->
            "silences"

        NotFoundRoute ->
            "missing"

        _ ->
            "alerts"
