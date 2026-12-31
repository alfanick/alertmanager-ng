-- Modified by Alertmanager NG for the silence filters and state tabs.


module Views.SilenceList.Views exposing (view)

import Data.SilenceStatus exposing (State(..))
import Html exposing (..)
import Html.Attributes exposing (..)
import Html.Events exposing (onClick)
import Html.Keyed
import Html.Lazy exposing (lazy2, lazy3)
import Silences.Types exposing (stateToString)
import Types exposing (Msg(..))
import Utils.String as StringUtils
import Utils.Types exposing (ApiData(..))
import Utils.Views exposing (error, loading)
import Views.FilterBar.Views as FilterBar
import Views.SilenceList.SilenceView
import Views.SilenceList.Types exposing (Model, SilenceListMsg(..), SilenceTab)


view : Model -> Html Msg
view { filterBar, tab, silences, showConfirmationDialog } =
    div [ class "silence-library" ]
        [ label [ for "filter-bar-matcher" ] [ text "Filter by matcher" ]
        , Html.map (MsgForFilterBar >> MsgForSilenceList) (FilterBar.view { showSilenceButton = False } filterBar)
        , lazy2 tabsView tab silences
        , lazy3 silencesView showConfirmationDialog tab silences
        ]


tabsView : State -> ApiData (List SilenceTab) -> Html Msg
tabsView currentTab tabs =
    div [ class "silence-tabs", attribute "role" "group", attribute "aria-label" "Silence state" ]
        (case tabs of
            Success silencesTabs ->
                List.map (\{ tab, count } -> tabView currentTab (Just count) tab) silencesTabs

            _ ->
                List.map (tabView currentTab Nothing) [ Active, Pending, Expired ]
        )


tabView : State -> Maybe Int -> State -> Html Msg
tabView currentTab count tab =
    button
        [ onClick (MsgForSilenceList (SetTab tab))
        , attribute "aria-pressed"
            (if tab == currentTab then
                "true"

             else
                "false"
            )
        ]
        [ text (StringUtils.capitalizeFirst (stateToString tab))
        , case count of
            Just n ->
                span [] [ text (String.fromInt n) ]

            Nothing ->
                text ""
        ]


silencesView : Maybe String -> State -> ApiData (List SilenceTab) -> Html Msg
silencesView showConfirmationDialog tab silencesTab =
    case silencesTab of
        Success tabs ->
            let
                silences =
                    tabs
                        |> List.filter (.tab >> (==) tab)
                        |> List.head
                        |> Maybe.map .silences
                        |> Maybe.withDefault []
            in
            if List.isEmpty silences then
                div [ class "silence-panel silence-empty", attribute "role" "status" ]
                    [ h2 [] [ text ("No " ++ stateToString tab ++ " silences") ]
                    , p [] [ text "Check another state or change the filter." ]
                    ]

            else
                Html.Keyed.ul [ class "silence-cards" ]
                    (List.map
                        (\silence ->
                            ( silence.id
                            , Views.SilenceList.SilenceView.view (showConfirmationDialog == Just silence.id) silence
                            )
                        )
                        silences
                    )

        Failure msg ->
            error msg

        _ ->
            loading
