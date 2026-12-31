-- Modified by Alertmanager NG for the silence cards and shared detail actions.


module Views.SilenceList.SilenceView exposing (actions, confirmation, stateBadge, view)

import Data.GettableSilence exposing (GettableSilence)
import Data.Matcher exposing (Matcher)
import Data.SilenceStatus exposing (State(..))
import Dict
import Html exposing (Html, a, button, div, h2, li, p, span, text)
import Html.Attributes exposing (attribute, class, href)
import Html.Events exposing (onClick)
import Silences.Types exposing (stateToString)
import Types exposing (Msg(..))
import Utils.Date exposing (dateTimeFormat)
import Utils.Filter
import Utils.List
import Utils.Views
import Views.FilterBar.Types as FilterBarTypes
import Views.Shared.Dialog as Dialog
import Views.SilenceForm.Parsing exposing (newSilenceFromMatchersAndComment)
import Views.SilenceList.Types exposing (SilenceListMsg(..))


view : Bool -> GettableSilence -> Html Msg
view showConfirmationDialog silence =
    let
        annotations =
            Maybe.withDefault Dict.empty silence.annotations

        title =
            if String.isEmpty (String.trim silence.comment) then
                silence.id

            else
                silence.comment
    in
    li [ class "silence-panel" ]
        [ div [ class "silence-row" ]
            [ stateBadge silence.status.state
            , span [ class "silence-meta" ]
                [ text
                    (case silence.status.state of
                        Active ->
                            "Ends " ++ dateTimeFormat silence.endsAt

                        Pending ->
                            "Starts " ++ dateTimeFormat silence.startsAt

                        Expired ->
                            "Expired " ++ dateTimeFormat silence.endsAt
                    )
                ]
            ]
        , h2 []
            [ a [ href ("#/silences/" ++ silence.id) ]
                [ text title, span [ attribute "aria-hidden" "true" ] [ text " →" ] ]
            ]
        , div [ class "silence-tags" ] (List.map matcherButton silence.matchers)
        , if Dict.isEmpty annotations then
            text ""

          else
            div [ class "silence-tags" ]
                (span [] [ text "Annotations" ] :: List.map Utils.Views.annotationButton (Dict.toList annotations))
        , div [ class "silence-row silence-footer" ]
            [ div [ class "silence-meta" ]
                [ if String.isEmpty silence.createdBy then
                    text ""

                  else
                    span [] [ text silence.createdBy ]
                , span [] [ text (dateTimeFormat silence.startsAt ++ " – " ++ dateTimeFormat silence.endsAt) ]
                ]
            , actions silence (MsgForSilenceList (ConfirmDestroySilence silence))
            ]
        , if showConfirmationDialog then
            confirmation silence False (MsgForSilenceList FetchSilences)

          else
            text ""
        ]


stateBadge : State -> Html Msg
stateBadge state =
    span [ class ("silence-state silence-" ++ stateToString state) ] [ text (stateToString state) ]


confirmation : GettableSilence -> Bool -> Msg -> Html Msg
confirmation silence refresh close =
    let
        pending =
            silence.status.state == Pending
    in
    Dialog.view <|
        Just
            { onClose = close
            , title =
                if pending then
                    "Delete this silence?"

                else
                    "Expire this silence?"
            , body =
                div []
                    [ p [] [ text silence.comment ]
                    , p [ class "silence-meta" ] [ text silence.id ]
                    , text
                        (if pending then
                            "This scheduled silence will no longer take effect."

                         else
                            "Matching alerts can send notifications again when the silence expires."
                        )
                    ]
            , footer =
                button
                    [ class "btn btn-danger"
                    , onClick (MsgForSilenceList (DestroySilence silence refresh))
                    ]
                    [ text
                        (if pending then
                            "Delete silence"

                         else
                            "Expire silence"
                        )
                    ]
            }


matcherButton : Matcher -> Html Msg
matcherButton matcher =
    let
        msg =
            FilterBarTypes.AddFilterMatcher False (Utils.Filter.fromApiMatcher matcher)
                |> MsgForFilterBar
                |> MsgForSilenceList
    in
    Utils.Views.labelButton (Just msg) (Utils.List.mstring matcher)


actions : GettableSilence -> Msg -> Html Msg
actions silence requestConfirmation =
    div [ class "silence-actions" ]
        (case silence.status.state of
            Expired ->
                [ a
                    [ class "btn btn-outline-info"
                    , href (newSilenceFromMatchersAndComment silence.matchers silence.comment)
                    ]
                    [ text "Recreate" ]
                ]

            state ->
                [ a [ class "btn btn-outline-info", href ("#/silences/" ++ silence.id ++ "/edit") ]
                    [ text "Edit" ]
                , button [ class "btn btn-outline-danger", onClick requestConfirmation ]
                    [ text
                        (if state == Pending then
                            "Delete"

                         else
                            "Expire"
                        )
                    ]
                ]
        )
