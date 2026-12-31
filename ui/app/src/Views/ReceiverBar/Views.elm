module Views.ReceiverBar.Views exposing (view)

import Html exposing (Html, button, div, input, li, text)
import Html.Attributes exposing (attribute, class, classList, id, style, value)
import Html.Events exposing (onBlur, onClick, onInput, onMouseEnter, onMouseLeave)
import Utils.Keyboard exposing (keys, onKeyDown)
import Utils.List
import Views.ReceiverBar.Types exposing (Model, Msg(..), Receiver)


view : Maybe String -> Model -> Html Msg
view maybeRegex model =
    if model.showReceivers || model.resultsHovered then
        viewDropdown model

    else
        viewResult maybeRegex model.receivers


viewResult : Maybe String -> List Receiver -> Html Msg
viewResult maybeRegex receivers =
    let
        unescapedReceiver =
            receivers
                |> List.filter (.regex >> Just >> (==) maybeRegex)
                |> List.map (.name >> Just)
                |> List.head
                |> Maybe.withDefault maybeRegex
    in
    li
        [ class "nav-item ml-auto"
        , style "position" "relative"
        , style "outline" "none"
        ]
        [ button
            [ onClick EditReceivers
            , class "btn ng-receiver"
            , style "cursor" "pointer"
            ]
            [ text (Maybe.withDefault "All receivers" unescapedReceiver ++ " ▾") ]
        ]


viewDropdown : Model -> Html Msg
viewDropdown { matches, fieldText, selectedReceiver } =
    let
        nextMatch =
            selectedReceiver
                |> Maybe.map ((\b a -> Utils.List.nextElem a b) <| matches)
                |> Maybe.withDefault (List.head matches)

        prevMatch =
            selectedReceiver
                |> Maybe.map ((\b a -> Utils.List.nextElem a b) <| List.reverse matches)
                |> Maybe.withDefault (Utils.List.lastElem matches)

        keyDown key =
            if key == keys.down then
                Select nextMatch

            else if key == keys.up then
                Select prevMatch

            else if key == keys.enter then
                selectedReceiver
                    |> Maybe.map .regex
                    |> Maybe.withDefault fieldText
                    |> FilterByReceiver

            else
                Noop
    in
    li
        [ class "nav-item ml-auto autocomplete-menu show"
        , onMouseEnter (ResultsHovered True)
        , onMouseLeave (ResultsHovered False)
        , style "position" "relative"
        , style "outline" "none"
        ]
        [ input
            [ id "receiver-field"
            , attribute "aria-label" "Filter receivers"
            , value fieldText
            , onBlur BlurReceiverField
            , onInput UpdateReceiver
            , onKeyDown keyDown
            , style "display" "block"
            , style "width" "100%"
            ]
            []
        , matches
            |> List.map (receiverField selectedReceiver)
            |> div [ class "dropdown-menu dropdown-menu-right" ]
        ]


receiverField : Maybe Receiver -> Receiver -> Html Msg
receiverField selected receiver =
    button
        [ classList [ ( "dropdown-item", True ), ( "active", selected == Just receiver ) ]
        , onClick (FilterByReceiver receiver.regex)
        ]
        [ text receiver.name ]
