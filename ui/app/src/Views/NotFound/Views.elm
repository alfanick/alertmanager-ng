module Views.NotFound.Views exposing (view)

import Html exposing (Html, a, text)
import Html.Attributes exposing (href)
import Types exposing (Msg)


view : Html Msg
view =
    a [ href "#/silences" ] [ text "View silences" ]
